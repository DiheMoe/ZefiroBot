package llmapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var ParamTypes = map[plugin.ParamType]string{
	plugin.ParamString:  "string",
	plugin.ParamInteger: "integer",
	plugin.ParamNumber:  "number",
	plugin.ParamBoolean: "boolean",
}

// 流里的错误没有 HTTP 状态码，适配器要先把自己协议的错误码换成意思相同的状态码。
// message 只用来分类，不能放进错误的文字，因为它可能带着 key 的一部分。
func Classify(status int, message string, err error) error {
	switch {
	// Anthropic 用 402 表示账单有问题，说 OpenAI 协议的别的服务商和中转站用它表示余额不足。
	case status == http.StatusPaymentRequired:
		return fmt.Errorf("%w：%w", port.ErrQuota, err)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("%w：%w", port.ErrRateLimited, err)
	// 不收图片的模型回的状态码各不相同，例如 OpenRouter 回 404，llama.cpp 回 500，所以先看错误信息。
	case rejectsImages(message):
		return fmt.Errorf("%w：%w", port.ErrRejected, err)
	case status == http.StatusRequestTimeout, status >= http.StatusInternalServerError:
		return fmt.Errorf("%w：%w", port.ErrUnavailable, err)
	case status == http.StatusBadRequest, status == http.StatusRequestEntityTooLarge, status == http.StatusUnsupportedMediaType, status == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w：%w", port.ErrRejected, err)
	}
	return err
}

func rejectsImages(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "image") && strings.Contains(message, "support")
}

// 流里的错误事件不经过 apiclient 的 Scrub，服务商在里面写回的 key 要在这里去掉。
func CallError(ctx context.Context, name, key string, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() == nil && errors.Is(err, apiclient.ErrBroken) {
		err = fmt.Errorf("%w：%w", port.ErrUnavailable, err)
	}
	return apiclient.Scrub(fmt.Errorf("调用 %s：%w", name, err), key)
}

// 中转站写的 code 可能是数字也可能是字符串，例如 429 和 "429"，其他样子也不能让解析失败。
type Code string

func (c *Code) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) != nil {
		s = string(data)
	}
	*c = Code(s)
	return nil
}

// 服务商自己的错误码也可能是数字，例如 1113，不能当成状态码，否则会被归成服务器错误。
func (c Code) Status() int {
	status, err := strconv.Atoi(string(c))
	if err != nil || status < http.StatusBadRequest || status > 599 {
		return 0
	}
	return status
}
