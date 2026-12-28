package imagesearch

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/markdown"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

const (
	ID              = "imagesearch"
	imageBytesLimit = 10 << 20
	notFoundText    = "没有找到足够相似的图片"
)

// Source 是一个搜图网站。
// 像不像由 Search 判断，没有足够像的就返回 nil。
// 网站用不了时返回 *Unavailable，别的错误会让整次搜索失败。
type Source interface {
	Search(ctx context.Context, image plugin.Image) (*Match, error)
}

// Details 一项占一行，例如“作者：某人”。
// Similarity 是百分数。
// Thumbnail 为 nil 时回复里不带图，搜到成人内容时要这样，否则机器人可能被 QQ 处罚。
type Match struct {
	Title      string
	Details    []string
	Similarity float64
	Links      []string
	Thumbnail  func(ctx context.Context) (plugin.Image, error)
}

// Reason 给用户看，Err 只进日志。
type Unavailable struct {
	Reason string
	Err    error
}

func (e *Unavailable) Error() string {
	if e.Err == nil {
		return e.Reason
	}
	return e.Reason + "：" + e.Err.Error()
}

func (e *Unavailable) Unwrap() error { return e.Err }

type service struct {
	logger *slog.Logger
}

func New(artworks, scenes Source, logger *slog.Logger) plugin.Plugin {
	s := &service{logger: logger}
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               ID,
			Name:             "搜图",
			Summary:          "查图片的出处，发送“搜图”查插画，发送“搜番”查番剧截图是哪一集",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			s.command("搜图", artworks),
			s.command("搜番", scenes),
		},
		Tools: []plugin.Tool{{
			Name:        "find_image_source",
			Description: "查一张图片的出处。用户问图片出自哪里、作者是谁、是哪部番的哪一集时用，不要凭画面猜。图片会上传到搜图网站。",
			Params: []plugin.Param{
				{Name: "image", Description: "图片的编号，或者写 " + plugin.LatestImage + "，表示用户最近发来的图片。", Type: plugin.ParamString, Required: true},
				{Name: "kind", Description: "artwork 查插画和漫画的作者和原图，anime 查番剧截图的集数和时间。", Type: plugin.ParamString, Enum: []string{"artwork", "anime"}, Required: true},
			},
			Permission: plugin.Everyone,
			Run: func(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
				return s.tool(ctx, call, map[string]Source{"artwork": artworks, "anime": scenes})
			},
		}},
	}
}

func (s *service) command(name string, source Source) plugin.Command {
	usage := fmt.Sprintf("把图片和“%s”放在同一条消息里发送，或者引用一张图片再发送“%s”", name, name)
	return plugin.Command{
		Names:      []string{name},
		Permission: plugin.Everyone,
		Kind:       plugin.NoArgs,
		Run: func(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
			images := slices.Concat(call.Images, call.QuotedImages)
			if len(images) == 0 {
				return plugin.Reply{Text: usage}, nil
			}
			image, err := images[0].Fetch(ctx, imageBytesLimit)
			switch {
			case errors.Is(err, plugin.ErrImageTooLarge):
				return plugin.Reply{Text: fmt.Sprintf("图片最大 %d MB", imageBytesLimit>>20)}, nil
			case errors.Is(err, plugin.ErrUnsupportedImage):
				return plugin.Reply{Text: "图片只能是 PNG、JPEG 或 GIF"}, nil
			case err != nil:
				return plugin.Reply{}, fmt.Errorf("下载图片：%w", err)
			}
			m, problem, err := s.search(ctx, source, image)
			if err != nil || problem != "" {
				return plugin.Reply{Text: problem}, err
			}
			return s.reply(ctx, m), nil
		},
	}
}

// problem 不为空时没有结果，它是给用户看的原因。
func (s *service) search(ctx context.Context, source Source, image plugin.Image) (m *Match, problem string, err error) {
	m, err = source.Search(ctx, image)
	if u, ok := errors.AsType[*Unavailable](err); ok {
		s.logger.WarnContext(ctx, "搜图网站用不了", "error", err)
		return nil, u.Reason, nil
	}
	if err == nil && m == nil {
		return nil, notFoundText, nil
	}
	return m, "", err
}

func (m *Match) facts() []string {
	return append(slices.Clone(m.Details), fmt.Sprintf("相似度：%.1f%%", m.Similarity))
}

// 标题和作者是网站上的人写的，所以不让它们排版。
func (s *service) reply(ctx context.Context, m *Match) plugin.Reply {
	var parts []string
	if m.Title != "" {
		parts = append(parts, "**"+markdown.Literal(m.Title)+"**")
	}
	for _, fact := range m.facts() {
		parts = append(parts, markdown.Literal(fact))
	}
	if links := markdownLinks(m.Links); links != "" {
		parts = append(parts, "来源："+links)
	}
	reply := plugin.Reply{Text: strings.Join(parts, "\n\n"), Markdown: true}
	if m.Thumbnail != nil {
		image, err := m.Thumbnail(ctx)
		if err != nil {
			s.logger.WarnContext(ctx, "下载搜到的图片失败，只回复文字", "error", err)
			return reply
		}
		reply.Images = []plugin.Image{image}
	}
	return reply
}

func markdownLinks(links []string) string {
	var parts []string
	for _, link := range links {
		u, err := url.Parse(link)
		if err != nil {
			continue
		}
		parts = append(parts, fmt.Sprintf("[%s](%s)", strings.TrimPrefix(u.Host, "www."), strings.NewReplacer("(", "%28", ")", "%29").Replace(u.String())))
	}
	return strings.Join(parts, "、")
}

func (s *service) tool(ctx context.Context, call plugin.ToolCall, sources map[string]Source) (plugin.ToolReply, error) {
	var args struct {
		Image string `json:"image"`
		Kind  string `json:"kind"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 find_image_source 的参数：%w", err)
	}
	image, problem, err := call.Image(ctx, args.Image)
	if err != nil || problem != "" {
		return plugin.ToolReply{Text: problem, Error: true}, err
	}
	m, problem, err := s.search(ctx, sources[args.Kind], image)
	if err != nil || problem != "" {
		return plugin.ToolReply{Text: problem}, err
	}
	var lines []string
	if m.Title != "" {
		lines = append(lines, "标题："+m.Title)
	}
	lines = append(lines, m.facts()...)
	return plugin.ToolReply{Text: strings.Join(append(lines, m.Links...), "\n")}, nil
}
