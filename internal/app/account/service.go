package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/password"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	SessionLifetime = 7 * 24 * time.Hour
	touchEvery      = time.Hour
	resetLifetime   = 5 * time.Minute
	// 私聊里生成的密码一直留在聊天记录里，不设期限的话，以后看到聊天记录的人都能用它登录，再把密码改掉。
	GeneratedPasswordLifetime = 24 * time.Hour

	minPasswordRunes = 8
	maxPasswordRunes = 64
	generatedRunes   = 12
	userAgentRunes   = 200
	// 每次登录都多一条记录，拿着密码的脚本不能让一个账号的登录记录无限多。
	sessionsPerAccount = 20

	AttemptWindow = 15 * time.Minute
	// 登录和申请重设按账号的限次都和地址一起计，知道别人的账号名或者 openid 的人从自己的地址锁不住他。
	loginLimitPerAccount   = 5
	loginLimitPerIP        = 20
	changeLimitPerAccount  = 5
	resetLimitPerAccount   = 3
	resetLimitPerIP        = 10
	confirmLimitPerAccount = 5
	giveBackTimeout        = time.Second
)

var (
	ErrWrongPassword      = refusal.New(refusal.Unauthenticated, "账号名、OpenID 或密码错误")
	ErrWrongOldPassword   = refusal.New(refusal.Invalid, "原密码错误")
	ErrSamePassword       = refusal.New(refusal.Invalid, "新密码不能与原密码相同")
	ErrRateLimited        = refusal.New(refusal.RateLimited, "尝试次数过多")
	ErrAccountFormat      = refusal.New(refusal.Invalid, "请填写账号名或 OpenID")
	ErrAccountName        = refusal.New(refusal.Invalid, "账号名必须是 2 到 20 个字符，只能包含字母、数字、下划线、连字符和汉字")
	ErrAccountNameTaken   = refusal.New(refusal.Conflict, "该账号名已被使用")
	ErrPasswordLength     = refusal.New(refusal.Invalid, "密码必须是 8 到 64 个字符")
	ErrNoReset            = refusal.New(refusal.NotFound, "重置申请不存在或已过期")
	ErrUnauthenticated    = refusal.New(refusal.Unauthenticated, "未登录或登录已失效")
	ErrNoSession          = refusal.New(refusal.NotFound, "登录记录不存在")
	ErrBusy               = refusal.New(refusal.Unavailable, "当前请求过多，请稍后再试")
	ErrBanned             = refusal.New(refusal.Forbidden, "你已被超级用户封禁，无法登录网页")
	ErrMustChangePassword = refusal.New(refusal.Forbidden, "请先修改密码")
	ErrGeneratedExpired   = refusal.New(refusal.Unauthenticated, fmt.Sprintf("私聊中生成的密码超过 %d 小时未修改，已失效，请在私聊中向机器人发送“%s”重新生成", int(GeneratedPasswordLifetime.Hours()), command.ResetPassword))
)

var (
	// 最长 20 个字，所以账号名不会是 32 位十六进制的 openid，按账号名和 openid 找账号不会混淆。
	accountNamePattern = regexp.MustCompile(`^[\p{Han}A-Za-z0-9_-]{2,20}$`)
	// 43、11 和 8 是 newToken 生成 32、8 和 6 个字节时的长度，改了字节数要一起改这里。
	sessionTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	resetTokenPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	resetCodePattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{8}$`)
)

// HashSlots 限制同时算几个密码哈希，因为 argon2id 每算一个要 19 MiB 内存，一批登录请求同时到达时不能都算。
// HashSlots 是 0 时所有算密码哈希和比对密码的请求都会一直等到 ctx 结束。
type Deps struct {
	Accounts  port.WebAccounts
	Resets    port.PasswordResets
	Attempts  port.AttemptCounter
	Members   *member.Service
	HashSlots int
	Logger    *slog.Logger
}

type Service struct {
	d       Deps
	hashing chan struct{}
}

func New(d Deps) *Service {
	return &Service{d: d, hashing: make(chan struct{}, d.HashSlots)}
}

func newToken(size int) string {
	b := make([]byte, size)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func validPassword(p string) bool {
	n := utf8.RuneCountInString(p)
	return n >= minPasswordRunes && n <= maxPasswordRunes
}

func (s *Service) acquire(ctx context.Context) (func(), error) {
	select {
	case s.hashing <- struct{}{}:
		return func() { <-s.hashing }, nil
	case <-ctx.Done():
		return nil, ErrBusy
	}
}

func (s *Service) hash(ctx context.Context, plain string) (string, error) {
	release, err := s.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return password.Hash(plain), nil
}

func (s *Service) verify(ctx context.Context, hash, plain string) (bool, error) {
	release, err := s.acquire(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	return password.Verify(hash, plain)
}

// 新密码会出现在回复里，所以只能在私聊里用。
// 新密码一直留在聊天记录里，所以用它登录以后要先改掉。
func (s *Service) ResetPassword(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor) (plain, name string, err error) {
	if workspace.Kind != plugin.Private {
		return "", "", accessrules.ErrPrivateOnly
	}
	plain = password.Generate(generatedRunes)
	hash, err := s.hash(ctx, plain)
	if err != nil {
		return "", "", err
	}
	if name, err = s.d.Accounts.ResetWebPassword(ctx, actor.ID, hash, true, time.Now()); err != nil {
		return "", "", err
	}
	s.d.Logger.InfoContext(ctx, "有人在私聊里重置了网页登录的密码", "openid", plugin.ShortID(actor.ID))
	return plain, name, nil
}

func accountName(raw string) (name, key string, err error) {
	name = norm.NFKC.String(strings.TrimSpace(raw))
	if !accountNamePattern.MatchString(name) {
		return "", "", ErrAccountName
	}
	return name, strings.ToLower(name), nil
}

// 填的是 openid 时 key 只用来计数，见 countKey，不用来找账号。
type signIn struct {
	login, key string
	named      bool
}

func parseSignIn(raw string) (signIn, bool) {
	login := strings.TrimSpace(raw)
	if _, key, err := accountName(login); err == nil {
		return signIn{login: login, key: key, named: true}, true
	}
	if plugin.ValidOpenID(login) {
		return signIn{login: login, key: strings.ToLower(login)}, true
	}
	return signIn{}, false
}

func (s *Service) find(ctx context.Context, in signIn) (rules.Account, error) {
	nameKey := ""
	if in.named {
		nameKey = in.key
	}
	return s.findAccount(ctx, in.login, nameKey)
}

func (s *Service) findAccount(ctx context.Context, login, nameKey string) (rules.Account, error) {
	account, err := s.d.Accounts.FindWebAccount(ctx, login, nameKey)
	if errors.Is(err, port.ErrNotFound) {
		return rules.Account{}, nil
	}
	return account, err
}

// 找到了账号时按它的 openid 计数，所以填账号名和填 openid 计在一起。
// 没有这个账号时按填的内容照样计数，所以只凭限次试不出一个账号名存不存在。
// 知道一个人 openid 的人仍然能试出某个账号名是不是这个人的，因为用这个名字猜满次数以后，这个人的 openid 也会被拒绝。
// openid 不算秘密，这个代价可以接受。
func countKey(in signIn, account rules.Account) string {
	if account.OpenID != "" {
		return account.OpenID
	}
	return in.key
}

// key 里有 IP 和用户填的内容，所以日志里只写 name，不写 key。
type limit struct {
	name, key string
	max       int64
}

// IP 排在前面，IP 超过上限时就不再给账号建计数的行，否则一个 IP 换着账号发请求能在表里建出无数行。
func loginLimits(key, ip string) []limit {
	return []limit{{"login:ip", "login:ip:" + ip, loginLimitPerIP}, {"login:account", "login:account:" + ip + ":" + key, loginLimitPerAccount}}
}

// 改密码要拿着这个账号的登录，别人碰不到 change:account 这个计数，所以它只按账号计，不分地址，拿到 Cookie 的人换着地址也不能不限次数地猜原来的密码。
func changeLimits(openid, ip string) []limit {
	return []limit{{"login:ip", "login:ip:" + ip, loginLimitPerIP}, {"change:account", "change:account:" + openid, changeLimitPerAccount}}
}

func resetLimits(key, ip string) []limit {
	return []limit{{"reset:ip", "reset:ip:" + ip, resetLimitPerIP}, {"reset:account", "reset:account:" + ip + ":" + key, resetLimitPerAccount}}
}

// 只有令牌的申请人能在 QQ 里用它的确认码，别人碰不到这个计数，所以只按 openid 计。
func confirmLimits(openid string) []limit {
	return []limit{{"confirm:account", "confirm:account:" + openid, confirmLimitPerAccount}}
}

// 先计数再做事，这样同时到达的请求也不会多做。
// 返回的是这次计到上限的那些限制，确定要计下这次尝试时交给 block。
func (s *Service) reserve(ctx context.Context, limits []limit) ([]limit, error) {
	var reached []limit
	for i, l := range limits {
		n, ok, err := s.d.Attempts.TakeAttempt(ctx, l.key, l.max, AttemptWindow)
		if err != nil {
			s.giveBack(ctx, limits[:i])
			return nil, err
		}
		if !ok {
			s.giveBack(ctx, limits[:i])
			return nil, ErrRateLimited
		}
		if n == l.max {
			reached = append(reached, l)
		}
	}
	return reached, nil
}

// 确定计下这次尝试以后才调用 block，它让到了上限的计数从这时起再拦 AttemptWindow。
// 计数时就延长的话，在上限前一次成功的登录也会让之前的失败多留一个 AttemptWindow。
// 失败的登录和到达的上限都不出现在别的日志里，不在这里记下来就看不出有人在猜密码。
func (s *Service) block(ctx context.Context, openid string, reached []limit) {
	for _, l := range reached {
		if err := s.d.Attempts.ExtendAttemptWindow(ctx, l.key, AttemptWindow); err != nil {
			s.d.Logger.WarnContext(ctx, "延长尝试次数的期限失败", "error", err)
		}
		s.d.Logger.WarnContext(ctx, "尝试的次数到了上限，暂时不再受理", "limit", l.name, "window", AttemptWindow.String(), "openid", plugin.ShortID(openid))
	}
}

// 请求到了期限也要退回，否则等不到算哈希的请求会一直占着次数，所以不用请求的 ctx。
// 退不回去时计数多了一次，只会拦得早一点，所以只记日志。
func (s *Service) giveBack(ctx context.Context, limits []limit) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), giveBackTimeout)
	defer cancel()
	for _, l := range limits {
		if err := s.d.Attempts.ReturnAttempt(ctx, l.key); err != nil {
			s.d.Logger.WarnContext(ctx, "退回尝试的次数失败", "error", err)
		}
	}
}

// 没有这个账号时也比对一次，花的时间和密码不对时一样，别人从响应的快慢试不出谁有哪个账号名。
var absentHash = sync.OnceValue(func() string { return password.Hash(newToken(16)) })

// 每次比对之前先占一次失败的次数，比对成功或者没能比对时再退回，所以同时到达多少请求，比对的次数都不超过上限。
// 到达上限以后不再比对，密码对了也返回 ErrRateLimited。
func (s *Service) checkPassword(ctx context.Context, limits []limit, account rules.Account, plain string, wrong error) (rules.Account, error) {
	reached, err := s.reserve(ctx, limits)
	if err != nil {
		return rules.Account{}, err
	}
	found := account.OpenID != ""
	hash := account.PasswordHash
	if !found {
		hash = absentHash()
	}
	ok := false
	if validPassword(plain) {
		ok, err = s.verify(ctx, hash, plain)
	}
	if err != nil {
		s.giveBack(ctx, limits)
		return rules.Account{}, err
	}
	if ok && found {
		s.giveBack(ctx, limits)
		return account, nil
	}
	s.block(ctx, account.OpenID, reached)
	return rules.Account{}, wrong
}

// 密码对了才说被封禁了或者生成的密码作废了，否则不知道密码的人能试出谁有哪个账号名。
func (s *Service) Login(ctx context.Context, login, plain, ip, userAgent string) (string, error) {
	in, ok := parseSignIn(login)
	if !ok {
		return "", ErrWrongPassword
	}
	account, err := s.find(ctx, in)
	if err != nil {
		return "", err
	}
	account, err = s.checkPassword(ctx, loginLimits(countKey(in, account), ip), account, plain, ErrWrongPassword)
	if err != nil {
		return "", err
	}
	banned, err := s.d.Members.Banned(ctx, account.OpenID)
	switch {
	case err != nil:
		return "", err
	case banned:
		return "", ErrBanned
	}
	now := time.Now()
	if account.MustChangePassword && !account.PasswordGeneratedAt.IsZero() && now.Sub(account.PasswordGeneratedAt) > GeneratedPasswordLifetime {
		return "", ErrGeneratedExpired
	}
	token := newToken(32)
	session := rules.Session{OpenID: account.OpenID, UserAgent: cleanUserAgent(userAgent), CreatedAt: now, LastUsedAt: now}
	err = s.d.Accounts.CreateWebSession(ctx, hashToken(token), session, account.PasswordHash, sessionsPerAccount)
	if errors.Is(err, port.ErrPasswordChanged) {
		return "", ErrWrongPassword
	}
	if err != nil {
		return "", err
	}
	s.d.Logger.InfoContext(ctx, "有人登录了网页", "openid", plugin.ShortID(account.OpenID))
	if err := s.d.Accounts.DeleteStaleWebSessions(ctx, now.Add(-SessionLifetime)); err != nil {
		s.d.Logger.WarnContext(ctx, "删除失效的网页登录失败", "error", err)
	}
	return token, nil
}

func cleanUserAgent(ua string) string {
	return truncate.Runes(hiddenchar.StripControls(ua), userAgentRunes)
}

// refreshed 为 true 时这次顺延了有效期，入口要重新设置 Cookie。
func (s *Service) Authenticate(ctx context.Context, token string) (session rules.Session, refreshed bool, err error) {
	session, err = s.sessionOf(ctx, token)
	switch {
	case err != nil:
		return rules.Session{}, false, err
	case session.MustChangePassword:
		return rules.Session{}, false, ErrMustChangePassword
	}
	return s.refresh(ctx, session)
}

// AuthenticateBeforePasswordChange 也放行还要先改密码的登录，只给看自己是谁、改密码和退出登录用。
func (s *Service) AuthenticateBeforePasswordChange(ctx context.Context, token string) (session rules.Session, refreshed bool, err error) {
	session, err = s.sessionOf(ctx, token)
	if err != nil {
		return rules.Session{}, false, err
	}
	return s.refresh(ctx, session)
}

// 每次都查封禁，被封禁的人的登录在下一次请求时删掉，解封以后要重新登录。
// 不在封禁时删掉他的全部登录，因为封禁和同时进行的登录各在各的事务里，那样会漏掉封禁时还没写进去的登录。
func (s *Service) sessionOf(ctx context.Context, token string) (rules.Session, error) {
	if !sessionTokenPattern.MatchString(token) {
		return rules.Session{}, ErrUnauthenticated
	}
	session, err := s.d.Accounts.WebSessionByToken(ctx, hashToken(token), time.Now().Add(-SessionLifetime))
	switch {
	case errors.Is(err, port.ErrNotFound):
		return rules.Session{}, ErrUnauthenticated
	case err != nil:
		return rules.Session{}, err
	}
	banned, err := s.d.Members.Banned(ctx, session.OpenID)
	switch {
	case err != nil:
		return rules.Session{}, err
	case banned:
		if err := s.d.Accounts.DeleteWebSession(ctx, session.OpenID, session.ID); err != nil && !errors.Is(err, port.ErrNotFound) {
			return rules.Session{}, err
		}
		return rules.Session{}, ErrUnauthenticated
	}
	return session, nil
}

func (s *Service) refresh(ctx context.Context, session rules.Session) (rules.Session, bool, error) {
	now := time.Now()
	if now.Sub(session.LastUsedAt) < touchEvery {
		return session, false, nil
	}
	if err := s.d.Accounts.TouchWebSession(ctx, session.ID, now); err != nil {
		return rules.Session{}, false, err
	}
	session.LastUsedAt = now
	return session, true, nil
}

func (s *Service) Logout(ctx context.Context, session rules.Session) error {
	err := s.d.Accounts.DeleteWebSession(ctx, session.OpenID, session.ID)
	switch {
	case errors.Is(err, port.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	s.d.Logger.InfoContext(ctx, "有人退出了网页登录", "openid", plugin.ShortID(session.OpenID))
	return nil
}

func (s *Service) Sessions(ctx context.Context, openid string) ([]rules.Session, error) {
	return s.d.Accounts.WebSessions(ctx, openid, time.Now().Add(-SessionLifetime))
}

func (s *Service) RevokeSession(ctx context.Context, openid string, id int64) error {
	err := s.d.Accounts.DeleteWebSession(ctx, openid, id)
	switch {
	case errors.Is(err, port.ErrNotFound):
		return ErrNoSession
	case err != nil:
		return err
	}
	s.d.Logger.InfoContext(ctx, "有人在网页上退出了自己的一个登录", "openid", plugin.ShortID(openid))
	return nil
}

func (s *Service) RevokeOtherSessions(ctx context.Context, session rules.Session) error {
	if err := s.d.Accounts.DeleteOtherWebSessions(ctx, session.OpenID, session.ID); err != nil {
		return err
	}
	s.d.Logger.InfoContext(ctx, "有人在网页上退出了自己的其他登录", "openid", plugin.ShortID(session.OpenID))
	return nil
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

// 密码不变，所以拿着密码的人还能再登录，这只防得住被拿走的 Cookie。
func (su *SuperUser) RevokeAllSessions(ctx context.Context, openid string) error {
	if err := su.s.d.Accounts.DeleteAllWebSessions(ctx, openid); err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户让一个人退出了所有的网页登录", "actor_openid", plugin.ShortID(su.actor.ID), "openid", plugin.ShortID(openid))
	return nil
}

func (s *Service) ChangePassword(ctx context.Context, session rules.Session, oldPlain, newPlain, ip string) error {
	if !validPassword(newPlain) {
		return ErrPasswordLength
	}
	// 改成原来的密码的话，私聊里生成的密码在聊天记录里照样能用。
	if newPlain == oldPlain {
		return ErrSamePassword
	}
	account, err := s.findAccount(ctx, session.OpenID, "")
	if err != nil {
		return err
	}
	verified, err := s.checkPassword(ctx, changeLimits(session.OpenID, ip), account, oldPlain, ErrWrongOldPassword)
	if err != nil {
		return err
	}
	hash, err := s.hash(ctx, newPlain)
	if err != nil {
		return err
	}
	err = s.d.Accounts.ChangeWebPassword(ctx, session.OpenID, hash, verified.PasswordHash, session.ID, time.Now())
	if errors.Is(err, port.ErrPasswordChanged) || errors.Is(err, port.ErrNotFound) {
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	s.d.Logger.InfoContext(ctx, "有人在网页上改了密码", "openid", plugin.ShortID(session.OpenID))
	return nil
}

// 没有这个账号时也返回一个令牌，只是什么也不存，用它确认时和令牌过期一样，所以别人试不出谁有哪个账号名。
// 新密码总要算哈希，花的时间才和有账号时一样。
// 确认码不返回，账号的主人在 QQ 里发了令牌以后，由 ConfirmationCode 交给他。
func (s *Service) RequestReset(ctx context.Context, login, newPlain, ip string) (string, time.Time, error) {
	in, ok := parseSignIn(login)
	if !ok {
		return "", time.Time{}, ErrAccountFormat
	}
	if !validPassword(newPlain) {
		return "", time.Time{}, ErrPasswordLength
	}
	account, err := s.find(ctx, in)
	if err != nil {
		return "", time.Time{}, err
	}
	reached, err := s.reserve(ctx, resetLimits(countKey(in, account), ip))
	if err != nil {
		return "", time.Time{}, err
	}
	s.block(ctx, account.OpenID, reached)
	hash, err := s.hash(ctx, newPlain)
	if err != nil {
		return "", time.Time{}, err
	}
	token := newToken(8)
	now := time.Now()
	if account.OpenID != "" {
		if err := s.d.Resets.SavePasswordReset(ctx, token, account.OpenID, hash, newToken(6), resetLifetime); err != nil {
			return "", time.Time{}, err
		}
	}
	return token, now.Add(resetLifetime), nil
}

// 申请的可能是骗 actor 发令牌的人，所以入口要先告诉 actor 确认以后会怎样，再给出确认码。
// 给出确认码和确认都只能在私聊里做，否则群里的人看到确认码就能把第二句话递给 actor，actor 不读警告也会照着发。
func (s *Service) ConfirmationCode(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, token string) (string, error) {
	if workspace.Kind != plugin.Private {
		return "", accessrules.ErrPrivateOnly
	}
	if !resetTokenPattern.MatchString(token) {
		return "", ErrNoReset
	}
	code, err := s.d.Resets.PasswordResetCode(ctx, token, actor.ID)
	if errors.Is(err, port.ErrNotFound) {
		return "", ErrNoReset
	}
	return code, err
}

// 对不上的次数按 actor 限制，这样骗 actor 照着别人给的确认码发的人猜不了几次。
func (s *Service) ConfirmReset(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, token, code string) error {
	if workspace.Kind != plugin.Private {
		return accessrules.ErrPrivateOnly
	}
	if !resetTokenPattern.MatchString(token) || !resetCodePattern.MatchString(code) {
		return ErrNoReset
	}
	limits := confirmLimits(actor.ID)
	reached, err := s.reserve(ctx, limits)
	if err != nil {
		return err
	}
	hash, err := s.d.Resets.TakePasswordReset(ctx, token, actor.ID, code)
	switch {
	case errors.Is(err, port.ErrNotFound):
		s.block(ctx, actor.ID, reached)
		return ErrNoReset
	case err != nil:
		s.giveBack(ctx, limits)
		return err
	}
	s.giveBack(ctx, limits)
	if _, err := s.d.Accounts.ResetWebPassword(ctx, actor.ID, hash, false, time.Now()); err != nil {
		return err
	}
	s.d.Logger.InfoContext(ctx, "有人确认了网页上申请的密码重设", "openid", plugin.ShortID(actor.ID))
	return nil
}

func (s *Service) AccountName(ctx context.Context, openid string) (string, error) {
	account, err := s.d.Accounts.FindWebAccount(ctx, openid, "")
	return account.Name, err
}

func (s *Service) SetAccountName(ctx context.Context, session rules.Session, raw string) error {
	name, key := "", ""
	if strings.TrimSpace(raw) != "" {
		var err error
		if name, key, err = accountName(raw); err != nil {
			return err
		}
	}
	err := s.d.Accounts.SetAccountName(ctx, session.OpenID, name, key, time.Now())
	switch {
	case errors.Is(err, port.ErrConflict):
		return ErrAccountNameTaken
	case errors.Is(err, port.ErrNotFound):
		return ErrUnauthenticated
	case err != nil:
		return err
	}
	s.d.Logger.InfoContext(ctx, "有人在网页上改了账号名", "openid", plugin.ShortID(session.OpenID))
	return nil
}
