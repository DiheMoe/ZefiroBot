package qqmessage

import (
	"errors"
	"net/http"

	"github.com/DiheMoe/ZerinoBot/api"
)

// Undelivered 报告平台明确没有收下这条消息，被拒收和被频控都算。
// 超时、断网和 5xx 不算，因为消息可能已经发出去了。
// 被动回复重试以后才被拒不算，因为之前的某一次可能已经发出去了。
// 401 不算，因为它是机器人自己的凭证出了问题。
// 本地校验没通过不算，因为消息是这里的代码拼的，校验不过要作为故障记日志，不能当成平台的原因给用户看。
func Undelivered(err error) (*api.Error, bool) {
	e, ok := errors.AsType[*api.Error](err)
	return e, ok && api.Rejected(err) && e.HTTPStatus != http.StatusUnauthorized
}

// Refused 报告平台拒收了这种发法的消息，换一种发法可能送到，例如去掉按钮或者改发主动消息。
// 被频控不算拒收，因为频控要求过一会儿再发，马上换一种发法再发违背了这个要求，改发主动消息还会占用主动消息的额度。
// 被动回复的时间或者次数用完时，即使同时被频控也算拒收，因为过一会儿再被动回复同样发不出去。
func Refused(err error) bool {
	_, ok := Undelivered(err)
	return ok && (errors.Is(err, api.ErrPassiveWindowClosed) || !errors.Is(err, api.ErrRateLimited))
}
