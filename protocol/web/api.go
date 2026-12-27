// Package web 是主程序给前端的 Web 接口的数据结构，前端的 TypeScript 类型由 tygo 从它生成。
//
// 响应都不能缓存，因为原文和管理面板的数据都只给有权看的人，浏览器和中间的缓存都不能留下副本。
// 状态码不是 2xx 时响应体是 Error，但路径不存在、方法不对和代理出错时不是，网页不能直接当成 JSON 解析。
// 写请求没有请求体也要带 Content-Type: application/json，否则是 415。
// openid 是网页的登录名，拿到别人的 openid 就能替他申请重设密码。
// 所以别人的 openid 只在只给超级用户的接口里完整给出，别人也能调用的接口最多给前 8 位。
// 头像的地址里可能有完整的 openid，别人的头像也只能在只给超级用户的接口里给出。
// 一天和一个月都从北京时间 0 点算起。
package web

const PathPrefix = "/api/web/v1/"

const SessionCookie = "zefiro_session"

const (
	CodeUnauthorized    = "UNAUTHORIZED"
	CodeForbidden       = "FORBIDDEN"
	CodeNotFound        = "NOT_FOUND"
	CodeInvalidArgument = "INVALID_ARGUMENT"
	CodeRateLimited     = "RATE_LIMITED"
	CodeGone            = "GONE"
	CodeConflict        = "CONFLICT"
	CodeUnavailable     = "UNAVAILABLE"
	CodeInternal        = "INTERNAL"
)

// Message 是给人看的中文，网页直接显示。
// Field 是出了问题的那个请求字段的 JSON 名字，网页靠它把 Message 写在那一项下面，对不到某一个字段时不出现。
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}
