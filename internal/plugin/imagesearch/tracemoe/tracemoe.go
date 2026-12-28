package tracemoe

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch/webimage"
)

const (
	searchURL = "https://api.trace.moe/search?anilistInfo&cutBorders"
	// 官方文档说低于 90% 的多半不对。
	minSimilarity = 0.9
)

type Client struct {
	web *webimage.Client
}

func New() *Client {
	return &Client{web: webimage.New("trace.moe")}
}

type response struct {
	Result []scene `json:"result"`
}

type scene struct {
	Anilist struct {
		Title struct {
			Native  string `json:"native"`
			Romaji  string `json:"romaji"`
			Chinese string `json:"chinese"`
		} `json:"title"`
		IsAdult bool   `json:"isAdult"`
		SiteURL string `json:"siteUrl"`
	} `json:"anilist"`
	EpisodeStart int     `json:"episode_start"`
	EpisodeEnd   int     `json:"episode_end"`
	At           float64 `json:"at"`
	Similarity   float64 `json:"similarity"`
	Image        string  `json:"image"`
}

func (c *Client) Search(ctx context.Context, image plugin.Image) (*imagesearch.Match, error) {
	status, body, err := c.web.Upload(ctx, searchURL, "image", image)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusBadRequest:
		return nil, &imagesearch.Unavailable{Reason: "trace.moe 处理不了这张图片"}
	case http.StatusPaymentRequired:
		return nil, &imagesearch.Unavailable{Reason: "trace.moe 今天的次数用完了，或者正有别人在搜，请稍后再试"}
	case http.StatusServiceUnavailable:
		return nil, &imagesearch.Unavailable{Reason: "trace.moe 正忙，请稍后再试"}
	default:
		return nil, &imagesearch.Unavailable{Reason: fmt.Sprintf("trace.moe 返回 HTTP %d", status)}
	}
	var r response
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, &imagesearch.Unavailable{Reason: "trace.moe 的响应格式已变更", Err: err}
	}
	if len(r.Result) == 0 || r.Result[0].Similarity < minSimilarity {
		return nil, nil
	}
	best := r.Result[0]
	title := best.Anilist.Title
	m := &imagesearch.Match{
		Title:      cmp.Or(title.Chinese, title.Native, title.Romaji),
		Details:    []string{"位置：" + best.position()},
		Similarity: best.Similarity * 100,
	}
	if m.Title != title.Native && title.Native != "" {
		m.Details = append([]string{"原名：" + title.Native}, m.Details...)
	}
	if best.Anilist.SiteURL != "" {
		m.Links = []string{best.Anilist.SiteURL}
	}
	if !best.Anilist.IsAdult && best.Image != "" {
		m.Thumbnail = func(ctx context.Context) (plugin.Image, error) { return c.web.Download(ctx, best.Image+"?size=l") }
	}
	return m, nil
}

// 特别篇和预告片没有集数，一个文件也可能有好几集。
func (s scene) position() string {
	at := time.Time{}.Add(time.Duration(s.At * float64(time.Second))).Format("15:04:05")
	switch s.EpisodeStart {
	case 0:
		return at
	case s.EpisodeEnd:
		return fmt.Sprintf("第 %d 集 %s", s.EpisodeStart, at)
	}
	return fmt.Sprintf("第 %d 到 %d 集 %s", s.EpisodeStart, s.EpisodeEnd, at)
}
