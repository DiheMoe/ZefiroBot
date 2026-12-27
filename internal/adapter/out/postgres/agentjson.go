package postgres

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type storedMessage struct {
	SpeakerID string        `json:"speaker_id"`
	Nickname  string        `json:"nickname"`
	Text      string        `json:"text"`
	Voices    []string      `json:"voices,omitempty"`
	Images    []storedImage `json:"images,omitempty"`
	Quote     *storedQuote  `json:"quote,omitempty"`
	At        time.Time     `json:"at"`
	Addressed bool          `json:"addressed"`
	ReplyTo   string        `json:"reply_to,omitempty"`
	SuperUser bool          `json:"super_user,omitempty"`
	Role      string        `json:"role,omitempty"`
}

// 空列表也存成 []，因为 decodeMessages 读到 NULL 会报错。
func encodeMessages(msgs []agent.Message) ([]byte, error) {
	stored := make([]storedMessage, len(msgs))
	for i, m := range msgs {
		stored[i] = storedMessage{
			SpeakerID: m.SpeakerID,
			Nickname:  m.Nickname,
			Text:      m.Text,
			Voices:    m.Voices,
			Images:    storedImagesOf(m.Images, false),
			Quote:     storedQuoteOf(m.Quote, false),
			At:        m.At,
			Addressed: m.Addressed,
			ReplyTo:   m.ReplyTo,
			SuperUser: m.SuperUser,
			Role:      string(m.Role),
		}
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("编码消息：%w", err)
	}
	return data, nil
}

func decodeMessages(data []byte) ([]agent.Message, error) {
	var stored []storedMessage
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析消息：%w", err)
	}
	msgs := make([]agent.Message, len(stored))
	for i, s := range stored {
		images, err := imagesOf(s.Images)
		if err != nil {
			return nil, err
		}
		quote, err := s.Quote.quote()
		if err != nil {
			return nil, err
		}
		msgs[i] = agent.Message{
			SpeakerID: s.SpeakerID,
			Nickname:  s.Nickname,
			Text:      s.Text,
			Voices:    s.Voices,
			Images:    images,
			Quote:     quote,
			At:        s.At,
			Addressed: s.Addressed,
			ReplyTo:   s.ReplyTo,
			SuperUser: s.SuperUser,
			Role:      plugin.Role(s.Role),
		}
	}
	return msgs, nil
}

type storedQuote struct {
	Text   string        `json:"text"`
	Voices []string      `json:"voices,omitempty"`
	Images []storedImage `json:"images,omitempty"`
}

// 队列和群聊记录里的图片之后可能还要下载，所以存着平台给的地址，会话日志里不存。
func storedQuoteOf(q *agent.Quote, withSource bool) *storedQuote {
	if q == nil {
		return nil
	}
	return &storedQuote{Text: q.Text, Voices: q.Voices, Images: storedImagesOf(q.Images, withSource)}
}

func (s *storedQuote) quote() (*agent.Quote, error) {
	if s == nil {
		return nil, nil
	}
	images, err := imagesOf(s.Images)
	if err != nil {
		return nil, err
	}
	return &agent.Quote{Text: s.Text, Voices: s.Voices, Images: images}, nil
}

type storedImage struct {
	Source      string `json:"source,omitempty"`
	Key         string `json:"key,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	Skipped     string `json:"skipped,omitempty"`
}

func storedImagesOf(images []agent.Image, withSource bool) []storedImage {
	if len(images) == 0 {
		return nil
	}
	stored := make([]storedImage, len(images))
	for i, img := range images {
		stored[i] = storedImage{Key: img.Key, ContentType: img.ContentType, Width: img.Width, Height: img.Height, Skipped: string(img.Skipped)}
		if withSource {
			stored[i].Source = img.DownloadURL
		}
	}
	return stored
}

// 不认识的跳过原因要报错，当成没跳过的话，这张图没有 key，加载失败以后整段的图片都会被永久换成占位。
func imagesOf(stored []storedImage) ([]agent.Image, error) {
	if len(stored) == 0 {
		return nil, nil
	}
	images := make([]agent.Image, len(stored))
	for i, s := range stored {
		images[i] = agent.Image{DownloadURL: s.Source, Key: s.Key, ContentType: s.ContentType, Width: s.Width, Height: s.Height, Skipped: agent.ImageSkip(s.Skipped)}
		if !images[i].Skipped.Valid() {
			return nil, fmt.Errorf("不认识图片的跳过原因 %q", s.Skipped)
		}
	}
	return images, nil
}

func encodeImages(images []agent.Image) ([]byte, error) {
	if len(images) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(storedImagesOf(images, true))
	if err != nil {
		return nil, fmt.Errorf("编码图片：%w", err)
	}
	return data, nil
}

func decodeImages(data []byte) ([]agent.Image, error) {
	if data == nil {
		return nil, nil
	}
	var stored []storedImage
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析图片：%w", err)
	}
	return imagesOf(stored)
}

func encodeQuote(q *agent.Quote) ([]byte, error) {
	if q == nil {
		return nil, nil
	}
	data, err := json.Marshal(storedQuoteOf(q, true))
	if err != nil {
		return nil, fmt.Errorf("编码引用的消息：%w", err)
	}
	return data, nil
}

func decodeQuote(data []byte) (*agent.Quote, error) {
	if data == nil {
		return nil, nil
	}
	var stored storedQuote
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析引用的消息：%w", err)
	}
	return stored.quote()
}

type storedUse struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type storedResult struct {
	UseID       string        `json:"use_id"`
	Name        string        `json:"name"`
	Text        string        `json:"text"`
	Error       bool          `json:"error,omitempty"`
	Restored    bool          `json:"restored,omitempty"`
	ClosesTools bool          `json:"closes_tools,omitempty"`
	Script      *storedScript `json:"script,omitempty"`
	Loads       []string      `json:"loads,omitempty"`
	Image       string        `json:"image,omitempty"`
	Shown       *storedImage  `json:"shown,omitempty"`
}

type storedScript struct {
	Links []string           `json:"links,omitempty"`
	Calls []storedScriptCall `json:"calls,omitempty"`
}

type storedScriptCall struct {
	Name       string `json:"name"`
	Args       string `json:"args"`
	Error      bool   `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

func encodeUses(uses []agent.ToolUse) ([]byte, error) {
	if len(uses) == 0 {
		return nil, nil
	}
	stored := make([]storedUse, len(uses))
	for i, u := range uses {
		stored[i] = storedUse{ID: u.ID, Name: u.Name, Args: u.Args}
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("编码工具调用：%w", err)
	}
	return data, nil
}

func decodeUses(data []byte) ([]agent.ToolUse, error) {
	if data == nil {
		return nil, nil
	}
	var stored []storedUse
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析工具调用：%w", err)
	}
	uses := make([]agent.ToolUse, len(stored))
	for i, s := range stored {
		uses[i] = agent.ToolUse{ID: s.ID, Name: s.Name, Args: s.Args}
	}
	return uses, nil
}

// 空列表也存成 []，因为 decodeResults 读到 NULL 会报错。
func encodeResults(results []agent.ToolResult) ([]byte, error) {
	stored := make([]storedResult, len(results))
	for i, r := range results {
		stored[i] = storedResult{UseID: r.UseID, Name: r.Name, Text: r.Text, Error: r.Error, Restored: r.Restored, ClosesTools: r.ClosesTools, Script: encodeScript(r.Script), Loads: r.Loads, Image: r.ImageKey}
		if r.ModelImage != nil {
			stored[i].Shown = &storedImagesOf([]agent.Image{*r.ModelImage}, false)[0]
		}
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("编码工具结果：%w", err)
	}
	return data, nil
}

func decodeResults(data []byte) ([]agent.ToolResult, error) {
	var stored []storedResult
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析工具结果：%w", err)
	}
	results := make([]agent.ToolResult, len(stored))
	for i, s := range stored {
		results[i] = agent.ToolResult{UseID: s.UseID, Name: s.Name, Text: s.Text, Error: s.Error, Restored: s.Restored, ClosesTools: s.ClosesTools, Script: decodeScript(s.Script), Loads: s.Loads, ImageKey: s.Image}
		if s.Shown != nil {
			shown, err := imagesOf([]storedImage{*s.Shown})
			if err != nil {
				return nil, err
			}
			results[i].ModelImage = &shown[0]
		}
	}
	return results, nil
}

func encodeScript(r *agent.ScriptRecord) *storedScript {
	if r == nil {
		return nil
	}
	stored := &storedScript{Links: r.Links, Calls: make([]storedScriptCall, len(r.Calls))}
	for i, c := range r.Calls {
		stored.Calls[i] = storedScriptCall{Name: c.Name, Args: c.Args, Error: c.Error, DurationMS: c.Duration.Milliseconds()}
	}
	return stored
}

func decodeScript(s *storedScript) *agent.ScriptRecord {
	if s == nil {
		return nil
	}
	r := &agent.ScriptRecord{Links: s.Links, Calls: make([]agent.ScriptCall, len(s.Calls))}
	for i, c := range s.Calls {
		r.Calls[i] = agent.ScriptCall{Name: c.Name, Args: c.Args, Error: c.Error, Duration: time.Duration(c.DurationMS) * time.Millisecond}
	}
	return r
}

// 日志里有的记忆没有 scope，读出来是空的范围，和现在的任何一份都对不上，所以之后第一轮会把记忆按现在的写法再附一次。
type storedRecall struct {
	Scope   string  `json:"scope,omitempty"`
	Subject string  `json:"subject,omitempty"`
	IDs     []int64 `json:"ids"`
	Text    string  `json:"text"`
}

func encodeRecalls(recalls []agent.Recall) ([]byte, error) {
	if len(recalls) == 0 {
		return nil, nil
	}
	stored := make([]storedRecall, len(recalls))
	for i, r := range recalls {
		stored[i] = storedRecall{Scope: string(r.Scope), Subject: r.Subject, IDs: r.IDs, Text: r.Text}
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("编码附上的记忆：%w", err)
	}
	return data, nil
}

func decodeRecalls(data []byte) ([]agent.Recall, error) {
	if data == nil {
		return nil, nil
	}
	var stored []storedRecall
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析附上的记忆：%w", err)
	}
	recalls := make([]agent.Recall, len(stored))
	for i, s := range stored {
		recalls[i] = agent.Recall{Scope: agent.MemoryScope(s.Scope), Subject: s.Subject, IDs: s.IDs, Text: s.Text}
	}
	return recalls, nil
}

type storedSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hash        string `json:"hash"`
}

func storedSkillsOf(skills []skill.Summary) []storedSkill {
	if skills == nil {
		return nil
	}
	stored := make([]storedSkill, len(skills))
	for i, s := range skills {
		stored[i] = storedSkill(s)
	}
	return stored
}

func skillsOf(stored []storedSkill) []skill.Summary {
	if stored == nil {
		return nil
	}
	skills := make([]skill.Summary, len(stored))
	for i, s := range stored {
		skills[i] = skill.Summary(s)
	}
	return skills
}

func encodeSkillCatalog(skills []skill.Summary) ([]byte, error) {
	if len(skills) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(storedSkillsOf(skills))
	if err != nil {
		return nil, fmt.Errorf("编码技能目录：%w", err)
	}
	return data, nil
}

func decodeSkillCatalog(data []byte) ([]skill.Summary, error) {
	if data == nil {
		return nil, nil
	}
	var stored []storedSkill
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析技能目录：%w", err)
	}
	return skillsOf(stored), nil
}
