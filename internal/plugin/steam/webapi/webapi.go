package webapi

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam"
)

const (
	apiURL       = "https://api.steampowered.com"
	communityURL = "https://steamcommunity.com"
	avatarURL    = "https://avatars.steamstatic.com"
	assetURL     = "https://shared.akamai.steamstatic.com/community_assets/images/apps"

	timeout          = 10 * time.Second
	maxBody          = 2 << 20
	userAgent        = "Mozilla/5.0 (compatible)"
	summariesPerCall = 100
	// 查得很慢也会遇到 429，接着重试几次常常就能成功。
	limitedTries = 4
	limitedWait  = 3 * time.Second
	refusedRest  = time.Hour
	gameTTL      = 24 * time.Hour

	publicVisibility = 3
)

type Client struct {
	http   *http.Client
	keys   plugin.APIKeys
	logger *slog.Logger

	mu      sync.Mutex
	turn    int
	limited map[int64]time.Time
	games   map[int64]cachedGame
}

type cachedGame struct {
	game    steam.Game
	expires time.Time
}

func New(keys plugin.APIKeys, logger *slog.Logger) *Client {
	return &Client{
		http:    &http.Client{Timeout: timeout},
		keys:    keys,
		logger:  logger,
		limited: map[int64]time.Time{},
		games:   map[int64]cachedGame{},
	}
}

func (c *Client) Ready(ctx context.Context) (bool, error) {
	keys, err := c.keys.APIKeys(ctx)
	return len(keys) > 0, err
}

// 被限速时看不出 key 对不对，当作接受。
func (c *Client) CheckAPIKey(ctx context.Context, secret string) (bool, error) {
	status, _, _, err := c.get(ctx, apiURL+"/ISteamUser/GetPlayerSummaries/v2/?steamids="+strconv.Itoa(steam.FriendCodeBase+1), keyHeader(secret))
	return !refused(status), err
}

func keyHeader(secret string) http.Header {
	return http.Header{"X-Webapi-Key": {secret}}
}

func refused(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func (c *Client) Sightings(ctx context.Context, ids []int64) ([]steam.Sighting, error) {
	var out []steam.Sighting
	for chunk := range slices.Chunk(ids, summariesPerCall) {
		list := make([]string, len(chunk))
		for i, id := range chunk {
			list[i] = strconv.FormatInt(id, 10)
		}
		body, err := c.withKey(ctx, apiURL+"/ISteamUser/GetPlayerSummaries/v2/?steamids="+strings.Join(list, ","))
		if err != nil {
			return nil, fmt.Errorf("查 Steam 账号的状态：%w", err)
		}
		sightings, err := parseSummaries(body)
		if err != nil {
			return nil, err
		}
		out = append(out, sightings...)
	}
	return out, nil
}

func parseSummaries(body []byte) ([]steam.Sighting, error) {
	var page struct {
		Response struct {
			Players []struct {
				SteamID    int64  `json:"steamid,string"`
				Name       string `json:"personaname"`
				AvatarHash string `json:"avatarhash"`
				Persona    int    `json:"personastate"`
				Visibility int    `json:"communityvisibilitystate"`
				GameID     string `json:"gameid"`
				GameName   string `json:"gameextrainfo"`
			} `json:"players"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("解析 Steam 账号的状态：%w", err)
	}
	out := make([]steam.Sighting, len(page.Response.Players))
	for i, p := range page.Response.Players {
		out[i] = steam.Sighting{
			ID:      p.SteamID,
			Name:    hiddenchar.StripControls(p.Name),
			Avatar:  p.AvatarHash,
			Persona: steam.Persona(p.Persona),
			Visible: p.Visibility == publicVisibility,
		}
		// 非 Steam 游戏的编号超过 32 位。
		if app, err := strconv.ParseUint(p.GameID, 10, 64); err == nil && app <= math.MaxUint32 {
			out[i].AppID, out[i].AppName = int64(app), hiddenchar.StripControls(p.GameName)
		}
	}
	return out, nil
}

var errKeysUnusable = errors.New("所有的 Steam API Key 都被限速或者拒绝")

// key 不放在网址里，因为网络错误的文字里带着网址。
func (c *Client) withKey(ctx context.Context, address string) ([]byte, error) {
	for try := range limitedTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(limitedWait):
			}
		}
		keys, err := c.keys.APIKeys(ctx)
		if err != nil {
			return nil, err
		}
		keys = c.awake(keys)
		if len(keys) == 0 {
			break
		}
		for _, key := range keys {
			status, header, body, err := c.get(ctx, address, keyHeader(key.Secret))
			switch {
			case err != nil:
				return nil, err
			case status == http.StatusOK:
				if !key.RefusedAt.IsZero() {
					c.setRefused(ctx, key, time.Time{})
				}
				return body, nil
			case status == http.StatusTooManyRequests:
				c.limit(key, header)
			case refused(status):
				c.setRefused(ctx, key, time.Now())
				c.logger.WarnContext(ctx, "Steam 不接受 API Key", "key_last4", key.Secret[max(0, len(key.Secret)-4):], "status", status)
			default:
				return nil, fmt.Errorf("steam 返回 HTTP %d", status)
			}
		}
	}
	return nil, errKeysUnusable
}

func (c *Client) awake(keys []plugin.APIKey) []plugin.APIKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	awake := slices.DeleteFunc(slices.Clone(keys), func(key plugin.APIKey) bool {
		return now.Before(c.limited[key.ID]) || now.Sub(key.RefusedAt) < refusedRest
	})
	if len(awake) == 0 {
		return nil
	}
	c.turn++
	first := c.turn % len(awake)
	return slices.Concat(awake[first:], awake[:first])
}

func (c *Client) limit(key plugin.APIKey, header http.Header) {
	seconds, err := strconv.Atoi(header.Get("Retry-After"))
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limited[key.ID] = time.Now().Add(min(time.Duration(seconds)*time.Second, refusedRest))
}

func (c *Client) setRefused(ctx context.Context, key plugin.APIKey, at time.Time) {
	key.RefusedAt = at
	if err := c.keys.SetRefused(ctx, key); err != nil {
		c.logger.WarnContext(ctx, "记不下 Steam 的 API Key 能不能用", "error", err)
	}
}

func (c *Client) Profile(ctx context.Context, ref steam.Ref) (steam.Profile, error) {
	path := "/id/" + url.PathEscape(ref.Vanity)
	if ref.ID != 0 {
		path = "/profiles/" + strconv.FormatInt(ref.ID, 10)
	}
	body, err := c.fetch(ctx, communityURL+path+"/?xml=1")
	if err != nil {
		return steam.Profile{}, fmt.Errorf("读取 Steam 个人资料：%w", err)
	}
	return parseProfile(body)
}

var avatarHash = regexp.MustCompile(`/([0-9a-f]{40})_full\.jpg$`)

func parseProfile(body []byte) (steam.Profile, error) {
	var page struct {
		ID      int64  `xml:"steamID64"`
		Name    string `xml:"steamID"`
		Privacy string `xml:"privacyState"`
		Avatar  string `xml:"avatarFull"`
		Error   string `xml:"error"`
	}
	if err := xml.Unmarshal(body, &page); err != nil {
		return steam.Profile{}, fmt.Errorf("解析 Steam 个人资料：%w", err)
	}
	if page.Error != "" {
		return steam.Profile{}, steam.ErrNoProfile
	}
	if page.ID == 0 || page.Privacy == "" {
		return steam.Profile{}, errors.New("个人资料里没有 ID 或者隐私状态")
	}
	p := steam.Profile{ID: page.ID, Name: hiddenchar.StripControls(page.Name), Public: page.Privacy == "public"}
	if m := avatarHash.FindStringSubmatch(page.Avatar); m != nil {
		p.Avatar = m[1]
	}
	return p, nil
}

// 不公开时 response 是空的。
func (c *Client) ShowsLibrary(ctx context.Context, id int64) (bool, error) {
	body, err := c.withKey(ctx, fmt.Sprintf("%s/IPlayerService/GetOwnedGames/v1/?steamid=%d&include_played_free_games=true", apiURL, id))
	if err != nil {
		return false, fmt.Errorf("读取 Steam 账号的游戏库：%w", err)
	}
	var page struct {
		Response struct {
			GameCount *int `json:"game_count"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return false, fmt.Errorf("解析 Steam 账号的游戏库：%w", err)
	}
	return page.Response.GameCount != nil, nil
}

// 只有带 key 的接口给出整个游戏库，key 的主人是对方的好友时可能看到只对好友公开的游戏库。
func (c *Client) OwnedGames(ctx context.Context, id int64) ([]steam.OwnedGame, bool, error) {
	body, err := c.withKey(ctx, fmt.Sprintf("%s/IPlayerService/GetOwnedGames/v1/?steamid=%d&include_appinfo=true&include_played_free_games=true", apiURL, id))
	if err != nil {
		return nil, false, fmt.Errorf("读取 Steam 账号的游戏库：%w", err)
	}
	var page struct {
		Response struct {
			GameCount *int `json:"game_count"`
			Games     []struct {
				AppID      int64  `json:"appid"`
				Name       string `json:"name"`
				Minutes    int    `json:"playtime_forever"`
				LastPlayed int64  `json:"rtime_last_played"`
			} `json:"games"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, false, fmt.Errorf("解析 Steam 账号的游戏库：%w", err)
	}
	games := make([]steam.OwnedGame, len(page.Response.Games))
	for i, g := range page.Response.Games {
		games[i] = steam.OwnedGame{Name: cmp.Or(hiddenchar.StripControls(g.Name), fmt.Sprintf("AppID %d", g.AppID)), Minutes: g.Minutes}
		if g.LastPlayed > 0 {
			games[i].LastPlayed = time.Unix(g.LastPlayed, 0)
		}
	}
	return games, page.Response.GameCount != nil, nil
}

// 不用要带 key 的 GetRecentlyPlayedGames，原因和 ShowsGame 一样。
func (c *Client) RecentGames(ctx context.Context, id int64) ([]steam.RecentGame, error) {
	body, err := c.fetch(ctx, fmt.Sprintf("%s/profiles/%d/?xml=1", communityURL, id))
	if err != nil {
		return nil, fmt.Errorf("读取 Steam 账号最近玩的游戏：%w", err)
	}
	var page struct {
		Games []struct {
			Name     string `xml:"gameName"`
			TwoWeeks string `xml:"hoursPlayed"`
			Total    string `xml:"hoursOnRecord"`
		} `xml:"mostPlayedGames>mostPlayedGame"`
	}
	if err := xml.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("解析 Steam 账号最近玩的游戏：%w", err)
	}
	games := make([]steam.RecentGame, len(page.Games))
	for i, g := range page.Games {
		twoWeeks, err1 := parseHours(g.TwoWeeks)
		total, err2 := parseHours(g.Total)
		if err := errors.Join(err1, err2); err != nil {
			return nil, fmt.Errorf("解析 Steam 账号最近玩的游戏：%w", err)
		}
		games[i] = steam.RecentGame{Name: hiddenchar.StripControls(g.Name), HoursTwoWeeks: twoWeeks, HoursTotal: total}
	}
	return games, nil
}

func parseHours(s string) (float64, error) {
	return strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
}

// 不带 key，因为 key 的主人可能是对方的好友，看到的比陌生人多。
func (c *Client) ShowsGame(ctx context.Context, id int64) (bool, error) {
	body, err := c.fetch(ctx, fmt.Sprintf("%s/miniprofile/%d/json", communityURL, id-steam.FriendCodeBase))
	if err != nil {
		return false, fmt.Errorf("读取 Steam 的公开状态：%w", err)
	}
	var page struct {
		InGame *struct {
			NonSteam bool `json:"is_non_steam"`
		} `json:"in_game"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return false, fmt.Errorf("解析 Steam 的公开状态：%w", err)
	}
	return page.InGame != nil && !page.InGame.NonSteam, nil
}

func (c *Client) Game(ctx context.Context, appID int64) (steam.Game, error) {
	c.mu.Lock()
	cached, found := c.games[appID]
	c.mu.Unlock()
	if found && time.Now().Before(cached.expires) {
		return cached.game, nil
	}
	// 按中国区查时，不在中国区卖的游戏没有详情。
	input := fmt.Sprintf(`{"ids":[{"appid":%d}],"context":{"language":"schinese","country_code":"US"},"data_request":{"include_assets":true}}`, appID)
	body, err := c.fetch(ctx, apiURL+"/IStoreBrowseService/GetItems/v1/?input_json="+url.QueryEscape(input))
	if err != nil {
		return steam.Game{}, fmt.Errorf("读取 Steam 游戏的详情：%w", err)
	}
	game, err := parseGame(body)
	if err != nil {
		return steam.Game{}, err
	}
	game.ID = appID
	c.mu.Lock()
	defer c.mu.Unlock()
	c.games[appID] = cachedGame{game: game, expires: time.Now().Add(gameTTL)}
	return game, nil
}

func parseGame(body []byte) (steam.Game, error) {
	var page struct {
		Response struct {
			Items []struct {
				Name   string `json:"name"`
				Assets struct {
					Icon string `json:"community_icon"`
				} `json:"assets"`
			} `json:"store_items"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return steam.Game{}, fmt.Errorf("解析 Steam 游戏的详情：%w", err)
	}
	if len(page.Response.Items) != 1 {
		return steam.Game{}, fmt.Errorf("steam 返回了 %d 个游戏的详情，应该是 1 个", len(page.Response.Items))
	}
	item := page.Response.Items[0]
	return steam.Game{Name: hiddenchar.StripControls(item.Name), Icon: item.Assets.Icon}, nil
}

func (c *Client) Avatar(ctx context.Context, hash string, large bool) ([]byte, error) {
	size := "medium"
	if large {
		size = "full"
	}
	return c.fetch(ctx, fmt.Sprintf("%s/%s_%s.jpg", avatarURL, hash, size))
}

func (c *Client) Icon(ctx context.Context, game steam.Game) ([]byte, error) {
	return c.fetch(ctx, fmt.Sprintf("%s/%d/%s.jpg", assetURL, game.ID, game.Icon))
}

func (c *Client) fetch(ctx context.Context, address string) ([]byte, error) {
	status, _, body, err := c.get(ctx, address, nil)
	if err == nil && status != http.StatusOK {
		err = &steam.Unavailable{Reason: fmt.Sprintf("Steam 返回 HTTP %d", status)}
	}
	return body, err
}

func (c *Client) get(ctx context.Context, address string, header http.Header) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("创建请求：%w", err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, unreachable(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, nil, nil, unreachable(err)
	}
	if len(body) > maxBody {
		return 0, nil, nil, &steam.Unavailable{Reason: "Steam 的响应太大"}
	}
	return resp.StatusCode, resp.Header, body, nil
}

func unreachable(err error) error {
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return &steam.Unavailable{Reason: "连接 Steam 超时", Err: err}
	}
	return &steam.Unavailable{Reason: "连不上 Steam", Err: err}
}
