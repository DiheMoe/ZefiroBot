package web

import "time"

// 主程序最多处理一个请求这么久，网页要等得比它久，否则会先放弃一个还在进行的请求。
const (
	RequestTimeoutSeconds         = 10
	ProviderRequestTimeoutSeconds = 20
	MCPRequestTimeoutSeconds      = 100
	PriceRequestTimeoutSeconds    = 80
	UploadRequestTimeoutSeconds   = 60
	TestMailRequestTimeoutSeconds = 20
)

type Document struct {
	Title     string    `json:"title"`
	Markdown  string    `json:"markdown"`
	ExpiresAt time.Time `json:"expires_at"`
}

// 没有这个账号和密码不对都是 401，网页不要把它当成登录失效。
// 私聊里生成的密码过期以后，密码对了也是 401，Message 里写着原因，网页要原样显示。
type Login struct {
	Account  string `json:"account"`
	Password string `json:"password"`
}

type Session struct {
	ID         int64     `json:"id"`
	UserAgent  string    `json:"user_agent"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	Current    bool      `json:"current"`
}

type Sessions struct {
	Sessions []Session `json:"sessions"`
}

const (
	MinPasswordRunes = 8
	MaxPasswordRunes = 64
)

const (
	MinAccountNameRunes = 2
	MaxAccountNameRunes = 20
)

// 没有这个账号时也是 201，只是确认的时候不成功，否则别人能试出谁有哪个账号名。
type PasswordResetRequest struct {
	Account  string `json:"account"`
	Password string `json:"password"`
}

type PasswordReset struct {
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expires_at"`
}

type PasswordChange struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

const (
	KindGroup   = "group"
	KindPrivate = "private"
)

// 角色是从群消息里看到的，私聊里和超级用户没说过话的群里是空的。
const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
)

const (
	RoleValidDays = 7
	VisibleDays   = 30
)

// MustChangePassword 为 true 时，除了 GET me、PUT me/password 和 DELETE session，需要登录的接口都是 403。
type Me struct {
	OpenID             string `json:"openid"`
	AccountName        string `json:"account_name"`
	Nickname           string `json:"nickname"`
	Avatar             string `json:"avatar"`
	SuperUser          bool   `json:"super_user"`
	MustChangePassword bool   `json:"must_change_password"`
}

// Name 为空时清掉账号名。
type AccountNameChange struct {
	Name string `json:"name"`
}

// Name 为空表示私聊或者查不到群名。
// LastSeenAt 在角色没变时最多每小时记一次，所以可能比他最后一次说话早将近一小时。
type Workspace struct {
	Kind       string     `json:"kind"`
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Role       string     `json:"role"`
	Manageable bool       `json:"manageable"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
}

type Workspaces struct {
	Workspaces []Workspace `json:"workspaces"`
}

const (
	SwitchByWorkspaceAdmin = "workspace_admin"
	SwitchBySuperUser      = "super_user"
)

// 智能对话借用插件的开关，所以也在 Plugins 里，ID 是 AgentPlugin。
const AgentPlugin = "agent"

type Plugin struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Summary          string `json:"summary"`
	Enabled          bool   `json:"enabled"`
	GloballyDisabled bool   `json:"globally_disabled"`
	Switchable       bool   `json:"switchable"`
	SwitchPermission string `json:"switch_permission"`
}

type Plugins struct {
	Plugins []Plugin `json:"plugins"`
}

type PluginSwitch struct {
	Enabled *bool `json:"enabled" tstype:"boolean,required"`
}

type GlobalPluginSwitch struct {
	Disabled *bool `json:"disabled" tstype:"boolean,required"`
}

// PrivateOnly 表示只在整理出这条记忆的那个私聊里用。
// WorkspaceKind、WorkspaceID 和 WorkspaceName 是记下这条的地方，只有个人记忆才有。
type Memory struct {
	ID            int64     `json:"id"`
	Content       string    `json:"content"`
	AuthorName    string    `json:"author_name"`
	Digested      bool      `json:"digested"`
	PrivateOnly   bool      `json:"private_only"`
	CreatedAt     time.Time `json:"created_at"`
	WorkspaceKind string    `json:"workspace_kind,omitempty"`
	WorkspaceID   string    `json:"workspace_id,omitempty"`
	WorkspaceName string    `json:"workspace_name,omitempty"`
}

type Memories struct {
	Memories []Memory `json:"memories"`
}

type PersonMemories struct {
	Enabled  bool     `json:"enabled"`
	Memories []Memory `json:"memories"`
}

type NewMemory struct {
	Content string `json:"content"`
}

// 关闭时删掉全部个人记忆和发言的检索记录，不能恢复。
type MemorySwitch struct {
	Enabled *bool `json:"enabled" tstype:"boolean,required"`
}

type ClearedMemories struct {
	Deleted int `json:"deleted"`
}
