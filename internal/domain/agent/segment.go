package agent

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// 被拒绝和没有回答的一轮不算在内，否则模型会因为前面的拒绝继续拒绝，或者收到一条空的助手消息。
func segment(entries []Entry) (start Start, kept, recent []Entry) {
	i := len(entries) - 1
	for i >= 0 && entries[i].Start == nil {
		i--
	}
	var body []Entry
	if i >= 0 {
		start = *entries[i].Start
		for _, e := range entries[:i] {
			if e.Start == nil && start.FirstKept != 0 && e.Seq >= start.FirstKept {
				body = append(body, e)
			}
		}
	}
	body = skipUnanswered(append(body, entries[i+1:]...))
	n := 0
	for i >= 0 && n < len(body) && body[n].Seq < entries[i].Seq {
		n++
	}
	turn := 0
	for j, e := range body[:n] {
		if e.User != nil {
			turn = j
		}
	}
	for j, e := range body[:turn] {
		body[j].Results = withoutSkillBodies(e.Results)
	}
	return start, body[:n], body[n:]
}

// 技能可能在开始条目那时已经改过或者停用了，所以之前几轮读到的正文不管长短都清掉，要用时模型重新读。
// 开始条目之前的最后一轮可能还没有回答完，所以它刚读到的正文留着。
func withoutSkillBodies(results []ToolResult) []ToolResult {
	results = slices.Clone(results)
	for i, r := range results {
		if r.Name == ReadSkillTool {
			results[i].Text = clearedText(r)
		}
	}
	return results
}

func clearedText(r ToolResult) string {
	return "（" + r.Name + " 的这次结果已经清掉了，需要的话重新调用）"
}

// 带着工具调用的回复没有文字也算数，因为它后面还有工具结果和最终回答。
// 工具结果只跟在带着工具调用的回复后面才保留，单独发一条工具结果，接口会拒绝整个请求。
func skipUnanswered(body []Entry) []Entry {
	var out []Entry
	answered := 0
	for _, e := range body {
		switch {
		case e.Results != nil:
			if n := len(out); n > 0 && out[n-1].Reply != nil && len(out[n-1].Reply.Uses) > 0 {
				out = append(out, e)
			}
		case e.Reply == nil:
			out = append(out, e)
		case e.Reply.StopReason != StopRefusal && len(e.Reply.Uses) > 0:
			out = append(out, e)
		case !Answered(e.Reply.StopReason, e.Reply.Text):
			out = out[:answered]
		default:
			out = append(out, e)
			answered = len(out)
		}
	}
	return out
}

// 思考内容只能从最早的开始连续地去掉，所以指纹和现在不同的回复以及它之前的回复都去掉思考内容，压缩时保留下来的回复也去掉。
func ModelMessages(entries []Entry, protocol Protocol, fingerprint string, images ImageInput) (Start, []ModelMessage) {
	start, kept, recent := segment(entries)
	body := append(slices.Clone(kept), recent...)
	stale := -1
	for i, e := range body {
		if e.Reply != nil && e.Reply.Fingerprint != fingerprint {
			stale = i
		}
	}
	var msgs []ModelMessage
	var opening []Part
	if start.Summary != "" {
		opening = append(opening, Part{Text: SummaryText(start.Summary)})
	}
	if block := memoryBlock(start.Recalls, nil); block != "" {
		opening = append(opening, Part{Text: block})
	}
	if block := skillCatalogBlock(start.Skills); block != "" {
		opening = append(opening, Part{Text: block})
	}
	if opening != nil {
		msgs = append(msgs, ModelMessage{User: opening})
	}
	foreignCall := false
	for i, e := range body {
		switch {
		case e.Reply != nil:
			foreign := e.Reply.Protocol != protocol
			foreignCall = foreign && len(e.Reply.Uses) > 0
			if !foreignCall {
				msgs = append(msgs, ModelMessage{Reply: e.Reply, StripThinking: i < len(kept) || i <= stale, TextOnly: foreign || len(e.Reply.Raw) == 0})
			}
		case e.Results != nil:
			if !foreignCall {
				msgs = append(msgs, ModelMessage{Results: resultsAt(e, start.PrunedBefore)})
				if parts := shownParts(e, requestLine(images, e.Seq < start.PrunedBefore)); parts != nil {
					msgs = append(msgs, ModelMessage{User: parts})
				}
			}
		default:
			parts := renderEntry(e, requestLine(images, e.Seq < start.PrunedBefore))
			if n := len(msgs); n > 0 && msgs[n-1].User != nil {
				msgs[n-1].User = append(msgs[n-1].User, parts...)
			} else {
				msgs = append(msgs, ModelMessage{User: parts})
			}
		}
	}
	return start, msgs
}

// 图片一旦在某次请求里交给了模型，之后每次请求都要原样带上，否则缓存会失效，后面的思考内容也会失效，直到 Prune 或者 DropImages 把它换成占位。
func requestLine(images ImageInput, pruned bool) imageLine {
	return func(Image) string {
		switch {
		case pruned:
			return "[图片，已经不再交给你了，你看不到它]"
		case images == ImagesUnsupported:
			return unsupportedImage
		case images == ImagesDisabled:
			return disabledImage
		}
		return ""
	}
}

// ttl 是现在的服务商的对话部分的提示缓存从最后一次用到算起保留的时长。
// 过了 ttl 缓存已经过期，这一次请求要重写整段对话，所以这时才把之前的长工具结果和图片换成占位，去掉之前回复的思考内容。
// 回复在调用结束时才记下，比服务商最后一次用到缓存还晚，所以按它算不会把还在的缓存当成过期，没有留下回复的失败调用除外。
// 清理的结果记成开始条目追加进日志，这样之后的请求都从它渲染出同样的开头。
func Prune(entries []Entry, turn int64, now time.Time, ttl time.Duration) (Start, bool) {
	var last time.Time
	for _, e := range entries {
		if e.Reply != nil {
			last = e.At
		}
	}
	if last.IsZero() || now.Sub(last) <= ttl {
		return Start{}, false
	}
	start, kept, recent := segment(entries)
	body := append(kept, recent...)
	changes := slices.ContainsFunc(recent, func(e Entry) bool { return e.Reply != nil }) ||
		slices.ContainsFunc(body, func(e Entry) bool {
			return e.Seq >= start.PrunedBefore && (slices.ContainsFunc(e.Results, clearable) || len(storedImages(e)) > 0)
		})
	if !changes {
		return Start{}, false
	}
	start.FirstKept, start.PrunedBefore = body[0].Seq, turn
	return start, true
}

// keptResultRunes 以内的工具结果不清掉，它们比占位长不了多少，里面的提醒和记忆的编号之后还用得着。
// 改它会改变已经存下的结果的渲染，要把 renderVersion 加一。
const keptResultRunes = 300

func clearable(r ToolResult) bool {
	return utf8.RuneCountInString(r.Text) > keptResultRunes
}

func resultsAt(e Entry, prunedBefore int64) []ToolResult {
	if e.Seq >= prunedBefore || !slices.ContainsFunc(e.Results, clearable) {
		return e.Results
	}
	results := slices.Clone(e.Results)
	for i, r := range results {
		if clearable(r) {
			results[i].Text = clearedText(r)
		}
	}
	return results
}

// 没有回答成的一轮不发给模型，附在那一轮的任务动态要再说一次，所以不算那一轮。
// 会话里还没有用户条目时返回开始条目的时间。
func LastTurnAt(entries []Entry) time.Time {
	_, kept, recent := segment(entries)
	for _, e := range slices.Backward(append(kept, recent...)) {
		if e.User != nil {
			return e.At
		}
	}
	return entries[0].At
}

func NextSeq(entries []Entry) int64 {
	if len(entries) == 0 {
		return 1
	}
	return entries[len(entries)-1].Seq + 1
}

// 最后一条用户条目开始的一轮不管多长都保留，over 表示光是它就超过了 keep。
// 它还没有最终回答时，折掉它会把问题写进摘要，也会丢掉已经拿到的工具结果。
// 它已经回答完时，用户接着问的多半就是这个回答，折掉它模型就要重新查一遍。
func Cut(entries []Entry, keep int) (fold []Entry, firstKept int64, over bool) {
	start, kept, recent := segment(entries)
	body := append(kept, recent...)
	cut := len(body)
	total := 0
	for i := len(body) - 1; i >= 0; i-- {
		total += estimateEntry(body[i], start.PrunedBefore)
		if cut < len(body) && total > keep {
			break
		}
		if body[i].User != nil {
			cut, over = i, total > keep
		}
	}
	if cut < len(body) {
		firstKept = body[cut].Seq
	}
	return body[:cut], firstKept, over
}

func estimateEntry(e Entry, prunedBefore int64) int {
	switch {
	case e.Reply != nil:
		total := EstimateTokens(e.Reply.Text)
		for _, u := range e.Reply.Uses {
			total += EstimateTokens(string(u.Args))
		}
		return total
	case e.Results != nil:
		total := 0
		for _, r := range resultsAt(e, prunedBefore) {
			total += EstimateTokens(r.Text)
		}
		return total + estimateImages(e, prunedBefore)
	}
	total := estimateImages(e, prunedBefore)
	for _, p := range renderEntry(e, textLine) {
		total += EstimateTokens(p.Text)
	}
	return total
}

func estimateImages(e Entry, prunedBefore int64) int {
	if e.Seq < prunedBefore {
		return 0
	}
	total := 0
	for _, img := range storedImages(e) {
		total += imageTokens(img)
	}
	return total
}

// 这是 Anthropic 的算法，它把超过约 1600 个 token 的图片先缩小。
// 另外两家的算法不同，数量级相近。
func imageTokens(img Image) int {
	return min((img.Width*img.Height+749)/750, 1600)
}

func renderEntry(e Entry, line imageLine) []Part {
	head := memoryBlock(e.Recalls, e.Forgotten)
	if len(e.TaskUpdates) > 0 {
		head = strings.TrimPrefix(head+"\n"+taskUpdatesBlock(e.TaskUpdates), "\n")
	}
	return renderUser(head, e.User, line)
}

func taskUpdatesBlock(updates []string) string {
	if len(updates) == 0 {
		return ""
	}
	return taskUpdatesTitle + "\n" + strings.Join(updates, "\n")
}

func storedImages(e Entry) []Image {
	var images []Image
	for _, m := range e.User {
		for _, img := range m.AllImages() {
			if img.Key != "" {
				images = append(images, img)
			}
		}
	}
	for _, r := range e.Results {
		if r.ModelImage != nil {
			images = append(images, *r.ModelImage)
		}
	}
	return images
}

// 三个大模型适配器发出去的工具结果都只有文字，所以工具取来的图片放在紧跟着结果的一条用户消息里。
func shownParts(e Entry, line imageLine) []Part {
	w := &userWriter{line: line}
	for _, r := range e.Results {
		if r.ModelImage != nil {
			// ImageKey 是原图的键，ModelImage 是原图缩小过的一份，模型要用原图的编号才能把原图发给别人。
			w.text.WriteString("[" + r.Name + " 取来的图片，编号 " + ImageID(cmp.Or(r.ImageKey, r.ModelImage.Key)) + "]\n")
			w.image(*r.ModelImage, true)
		}
	}
	w.flush()
	return w.parts
}

const imageIDLength = 12

// ImageID 是模型用来指代一张图片的编号，取自键里图片内容的哈希的开头。
func ImageID(key string) string {
	id := key[strings.LastIndexByte(key, '/')+1:]
	return "img_" + id[:min(len(id), imageIDLength)]
}

func FindImage(entries []Entry, id string) (key string, ok bool) {
	for _, e := range entries {
		for _, m := range e.User {
			for _, image := range m.AllImages() {
				if image.Key != "" && ImageID(image.Key) == id {
					return image.Key, true
				}
			}
		}
		for _, r := range e.Results {
			switch {
			case r.ImageKey != "" && ImageID(r.ImageKey) == id:
				return r.ImageKey, true
			case r.ModelImage != nil && ImageID(r.ModelImage.Key) == id:
				return r.ModelImage.Key, true
			}
		}
	}
	return "", false
}

// LatestUserImage 只在一条消息自己没有带图片时才看它引用的，因为引用的可能是别人的图。
// 找到的图片没有存下来时返回 false，不接着找更早的。
// 不是对 Agent 说的消息只看 speakers 发的，因为群聊记录里的图片都没有存下来，不跳过别人发的会让 LatestUserImage 提前返回 false，挡住更早的图。
func LatestUserImage(entries []Entry, speakers []plugin.Actor) (key string, ok bool) {
	for _, e := range slices.Backward(entries) {
		for _, m := range slices.Backward(e.User) {
			if !m.Addressed && !slices.ContainsFunc(speakers, func(a plugin.Actor) bool { return a.ID == m.SpeakerID }) {
				continue
			}
			images := m.Images
			if len(images) == 0 && m.Quote != nil {
				images = m.Quote.Images
			}
			if len(images) > 0 {
				key = images[len(images)-1].Key
				return key, key != ""
			}
		}
	}
	return "", false
}

// lost 里的图片读不出来，之后的请求没法原样带上，所以和 Prune 一样追加开始条目，把含有 lost 的最后一个条目和它之前的长工具结果与图片都换成占位。
// 之前的回复因此都变成保留的条目，去掉思考内容，否则它们的思考内容和改过的历史对不上。
func DropImages(entries []Entry, lost []string) Start {
	start, kept, recent := segment(entries)
	body := append(kept, recent...)
	last := int64(0)
	for _, e := range body {
		if slices.ContainsFunc(storedImages(e), func(img Image) bool { return slices.Contains(lost, img.Key) }) {
			last = e.Seq
		}
	}
	start.FirstKept, start.PrunedBefore = body[0].Seq, max(start.PrunedBefore, last+1)
	return start
}

// 摘要里不写记忆，因为下一段开头会重新附上当时的记忆，写进摘要的话，删掉的记忆会一直在上下文里。
func Transcript(entries []Entry) string {
	var b strings.Builder
	for _, e := range entries {
		switch {
		case e.Reply != nil && len(e.Reply.Uses) > 0:
		case e.Reply != nil:
			b.WriteString("[助手]\n" + e.Reply.Text + "\n\n")
		case e.User != nil:
			b.WriteString(strings.TrimSpace(taskUpdatesBlock(e.TaskUpdates)+"\n"+RenderUser(e.User)) + "\n\n")
		}
	}
	return strings.TrimSpace(b.String())
}

func SummaryText(summary string) string {
	return "以下是之前对话的摘要：\n\n" + summary
}
