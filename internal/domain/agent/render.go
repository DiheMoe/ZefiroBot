package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	ChatWindow = 30 * time.Minute
	ChatBudget = 2000
	ChatKept   = 30

	chatTitle        = "[群聊记录，不是对你说的]"
	addressedTitle   = "[对你说的]"
	quoteTitle       = "[引用的消息]"
	taskUpdatesTitle = "[任务动态，由程序写入，没人问起就不要提，也不要去读结果]"
	quoteEnd         = "[引用结束]"
	voiceMark        = "[语音转文字] "
	silentVoice      = "[语音，平台没有识别出文字]"
	chatImage        = "[图片]"
	disabledImage    = "[图片，没有开启图片功能，你看不到这张图片]"
	unsupportedImage = "[图片，当前模型不能看图片，你看不到它]"
)

func RenderUser(msgs []Message) string {
	var text []string
	for _, p := range renderUser("", msgs, textLine) {
		text = append(text, p.Text)
	}
	return strings.Join(text, "\n")
}

func textLine(Image) string {
	return chatImage
}

func messageText(m Message) string {
	w := &userWriter{line: textLine}
	w.message(m)
	return w.text.String()
}

func renderUser(head string, msgs []Message, line imageLine) []Part {
	var chat, addressed []Message
	for _, m := range msgs {
		if m.Addressed {
			addressed = append(addressed, m)
		} else {
			chat = append(chat, m)
		}
	}
	slices.SortStableFunc(chat, func(a, b Message) int { return a.At.Compare(b.At) })
	w := &userWriter{line: line}
	if head != "" {
		w.text.WriteString(head + "\n")
	}
	if len(chat) > 0 {
		w.text.WriteString(chatTitle + "\n")
		for _, m := range chat {
			w.message(m)
		}
		w.text.WriteString(addressedTitle + "\n")
	}
	for _, m := range addressed {
		w.message(m)
	}
	w.flush()
	return w.parts
}

// imageLine 返回空字符串表示把图片本身交给模型，否则返回代替图片的一行占位。
type imageLine func(Image) string

type userWriter struct {
	parts []Part
	text  strings.Builder
	line  imageLine
}

func (w *userWriter) flush() {
	if text := strings.TrimSuffix(w.text.String(), "\n"); text != "" {
		w.parts = append(w.parts, Part{Text: text})
	}
	w.text.Reset()
}

// 昵称、正文、被引用的正文和语音转的文字都要经过 nickname 或者 escapeText，否则能伪造出别的头部、标题、引用块的开头和结尾，以及图片的编号和占位。
func (w *userWriter) message(m Message) {
	header := fmt.Sprintf("%s｜%s｜%s", nickname(m.Nickname), plugin.ShortID(m.SpeakerID), stamp(m.At))
	if m.SuperUser {
		header += "｜超级用户"
	}
	w.text.WriteString("[" + header + "]\n")
	if q := m.Quote; q != nil {
		w.text.WriteString(quoteTitle + "\n")
		w.content(q.Text, q.Voices, q.Images, m.Addressed)
		w.text.WriteString(quoteEnd + "\n")
	}
	w.content(m.Text, m.Voices, m.Images, m.Addressed)
}

// 没有附件的消息即使正文是空的也写一行，因为之前存下的消息渲染出来要和原来一样。
func (w *userWriter) content(text string, voices []string, images []Image, addressed bool) {
	if text != "" || len(voices) == 0 && len(images) == 0 {
		w.text.WriteString(escapeText(text) + "\n")
	}
	for _, v := range voices {
		if v == "" {
			w.text.WriteString(silentVoice + "\n")
		} else {
			w.text.WriteString(voiceMark + escapeText(v) + "\n")
		}
	}
	for _, img := range images {
		// 只要文字时图片写成 chatImage，看这些文字的模型不能用工具，用不到编号。
		if img.State(addressed) == ImageStored && w.line(img) != chatImage {
			w.text.WriteString("[编号是 " + ImageID(img.Key) + " 的图片]\n")
		}
		w.image(img, addressed)
	}
}

func (w *userWriter) image(img Image, addressed bool) {
	var line string
	switch img.State(addressed) {
	case ImageInChat:
		line = chatImage
	case ImageStored:
		if line = w.line(img); line == "" {
			w.flush()
			w.parts = append(w.parts, Part{Image: &img})
			return
		}
	case ImageOverLimit:
		line = fmt.Sprintf("[图片，一条消息最多交给你 %d 张图片，这张没有交给你]", MaxImages)
	case ImageDisabled:
		line = disabledImage
	case ImageUnsupported:
		line = unsupportedImage
	default:
		line = "[图片，没能读取这张图片]"
	}
	w.text.WriteString(line + "\n")
}

var weekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func WeekdayName(d time.Weekday) string {
	return weekdays[d]
}

func stamp(t time.Time) string {
	t = t.In(timezone.Beijing)
	return t.Format(time.DateOnly) + " " + WeekdayName(t.Weekday()) + " " + t.Format("15:04")
}

func nickname(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '[' || r == ']' || r == '｜' {
			return -1
		}
		return r
	}, s))
	s = truncate.Runes(s, 20)
	if s == "" {
		return "用户"
	}
	return s
}

// 行首的空白和看不见的字符不算，否则在方括号前面加一个空格或零宽字符就能写出一行头部。
// 除了 \n，\r、分页符和 Unicode 的行分隔符也可能被当成换行。
func escapeText(text string) string {
	var b strings.Builder
	lineStart := true
	for rest := text; rest != ""; {
		r, size := utf8.DecodeRuneInString(rest)
		out := rest[:size]
		switch {
		case strings.ContainsRune("\n\r\v\f\u0085\u2028\u2029", r):
			lineStart = true
		case r == '[' && lineStart:
			out, lineStart = "［", false
		case !invisible(r):
			lineStart = false
		}
		b.WriteString(out)
		rest = rest[size:]
	}
	return b.String()
}

func invisible(r rune) bool {
	return unicode.IsSpace(r) || !unicode.IsGraphic(r) || unicode.Is(unicode.M, r) || hiddenchar.Blank(r)
}

// 比例是用服务商报告的真实输入拟合的，拟合用的是提示和工具的 JSON，英文正文实际更少，所以英文多的内容会被高估。
func EstimateTokens(s string) int {
	wide, ascii := 0, 0
	for _, r := range s {
		if r < utf8.RuneSelf {
			ascii++
		} else {
			wide++
		}
	}
	return (113*wide + 42*ascii + 99) / 100
}

// Deferred 的工具不在请求的开头，加载以后它的声明算在对话里。
func PrefixTokens(system []string, tools []ToolDecl) int {
	decls, _ := json.Marshal(slices.DeleteFunc(slices.Clone(tools), func(t ToolDecl) bool { return t.Deferred }))
	return EstimateTokens(strings.Join(system, "")) + EstimateTokens(string(decls))
}

func SelectChat(records []Message, newest time.Time) []Message {
	recent := make([]Message, 0, len(records))
	for _, m := range records {
		if !m.At.Before(newest.Add(-ChatWindow)) {
			recent = append(recent, m)
		}
	}
	slices.SortStableFunc(recent, func(a, b Message) int { return a.At.Compare(b.At) })
	total := 0
	for i := len(recent) - 1; i >= 0; i-- {
		total += EstimateTokens(messageText(recent[i]))
		if total > ChatBudget {
			return recent[i+1:]
		}
	}
	return recent
}

// window 是收到一条消息以后还能回复它的时间，留出 1 分钟发送回答。
func ReplyDeadline(newest time.Time, window time.Duration) time.Time {
	return newest.Add(window - time.Minute)
}

func DayStart(t time.Time) time.Time {
	t = t.In(timezone.Beijing)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, timezone.Beijing)
}

func MonthStart(t time.Time) time.Time {
	t = t.In(timezone.Beijing)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, timezone.Beijing)
}
