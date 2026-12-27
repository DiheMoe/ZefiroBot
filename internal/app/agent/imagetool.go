package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	dailyImages = 10
	// 比工具的上限短，这样超时的时候来得及告诉模型，画好以后也来得及存。
	imageTimeout     = 180 * time.Second
	imageToolTimeout = imageTimeout + 30*time.Second
)

const (
	oneImagePerTurnText = "一次回答最多画一张图，这张没有画。"
	unseenText          = "你看不到画出来的图，不要描述图里的细节。"
	opaqueModelText     = "没有画。%s 画不了透明背景，model 换成能画的再调用一次。"
	stillDrawingText    = "没有画。一次只能画一张图，等另一张画好再画。"
	imageDrawnText      = "图片画好了，编号 %s，程序会把它放在你的回答前面一起发给用户。之后又画了别的图时只带最后那张。回答里用一两句话说明画了什么就行，不要写图片的编号、链接或者代码。" + unseenText
)

var (
	tooManySourcesText = fmt.Sprintf("没有画。原图最多 %d 张，加起来不能超过 %d MB。", port.MaxSourceImages, port.MaxSourceBytes>>20)
	dailyImagesText    = fmt.Sprintf("每人每天最多画 %d 张图，发起这一轮的人今天已经画满了，这张没有画。北京时间次日 0 点以后才能再画。", dailyImages)
)

var imageModelStrengths = map[rules.ImageModel]string{
	rules.GeminiNanoBanana3:     "Google 最新的，适合日常画图和改图",
	rules.GeminiNanoBanana21:    "画得快，图上的文字写得清楚，适合连着改同一张图",
	rules.GeminiNanoBananaPro:   "又叫 Nano Banana Pro，适合要求多的复杂画面，最贵",
	rules.GeminiNanoBanana2:     "又叫 Nano Banana 2，上一代，比 2.1 贵",
	rules.GeminiNanoBanana2Lite: "又叫 Nano Banana 2 Lite，画得最快，不适合参考好几张图和连着改图",
	rules.GPTImage26Flare:       "先构思再画，适合文字多、排版或者关系复杂的画面，比 2.5 贵",
	rules.GPTImage26Sunburst:    "先构思再画，适合细节多的画面和精细改图，比 2.5 贵",
	rules.GPTImage25Flare:       "画得快，便宜，适合日常画图",
	rules.GPTImage25Sunburst:    "慢一些，便宜，改图更精细",
}

func (l *loop) generateImageTool() plugin.Tool {
	tool := plugin.Tool{
		Name:        rules.GenerateImageTool,
		Description: "按描述画一张图，或者修改、合成用户发来的图、你画过的图和取到的头像，和你的回答一起发给用户。流程图、示意图和数据图表不要用它，因为画出来的字和数字常常是错的。一次回答最多画一张，要等几十秒。",
		Params: []plugin.Param{
			{Name: "prompt", Description: "要画什么，写成一段完整的描述，包括主体、动作、场景、构图、光线、色调和风格。用户的要求都要写上，没说的由你补全。图上的文字原样写出来，并写明位置。改图时写明改哪里、改成什么样、其余保持不变，有几张原图时用第一张、第二张来指。画图的模型看不到聊天记录。", Type: plugin.ParamString, Required: true},
			{Name: "images", Description: "要修改或者参考的图片的编号，用逗号隔开。", Type: plugin.ParamString},
			{Name: "aspect_ratio", Description: "宽高比。默认改图沿用原图，画新图是 1:1，有几张原图时要写。", Type: plugin.ParamString, Enum: []string{"1:1", "3:4", "4:3", "9:16", "16:9"}},
		},
		Permission: plugin.Everyone,
		Run:        l.generateImage,
	}
	if l != nil {
		tool.Params = append(tool.Params, l.imageModelParam())
		if models := l.transparentModels(); len(models) > 0 {
			tool.Params = append(tool.Params, plugin.Param{Name: "transparent", Description: "要不要透明背景，画贴纸、表情包、图标和抠图时用，再改这样的图时也要写，否则背景会被填上。prompt 里不要写棋盘格。只有这些模型能画：" + strings.Join(models, "、") + "。", Type: plugin.ParamBoolean})
		}
	}
	return tool
}

func (l *loop) imageModelParam() plugin.Param {
	param := plugin.Param{Name: "model", Type: plugin.ParamString}
	var strengths strings.Builder
	for _, m := range l.drawingModels {
		param.Enum = append(param.Enum, string(m.Name))
		fmt.Fprintf(&strengths, "%s %s。", m.Name, imageModelStrengths[m.Name])
	}
	if preset, ok := l.drawingModel(""); ok {
		param.Description = fmt.Sprintf("用哪个模型画，不写时用 %s。用户指定了，或者另一个明显更合适时才写。", preset.Name)
	} else {
		param.Description, param.Required = "用哪个模型画。用户没有指定时由你按要画的内容挑。", true
	}
	param.Description += strengths.String()
	return param
}

func (l *loop) transparentModels() []string {
	var names []string
	for _, m := range l.drawingModels {
		if rules.DrawsTransparent(m.Name) {
			names = append(names, string(m.Name))
		}
	}
	return names
}

func (l *loop) drawingModel(name string) (llm.DrawingModel, bool) {
	wanted := cmp.Or(rules.ImageModel(name), l.settings.Image.Model)
	i := slices.IndexFunc(l.drawingModels, func(m llm.DrawingModel) bool { return m.Name == wanted })
	if i < 0 {
		return llm.DrawingModel{}, false
	}
	return l.drawingModels[i], true
}

func (l *loop) generateImage(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Prompt      string `json:"prompt"`
		Images      string `json:"images"`
		AspectRatio string `json:"aspect_ratio"`
		Model       string `json:"model"`
		Transparent bool   `json:"transparent"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 generate_image 的参数：%w", err)
	}
	if strings.TrimSpace(args.Prompt) == "" {
		return toolError("prompt 不能为空。"), nil
	}
	// 没有默认的画图模型时 model 是必填的，所以一定找得到。
	model, _ := l.drawingModel(args.Model)
	if args.Transparent && !rules.DrawsTransparent(model.Name) {
		return toolError(fmt.Sprintf(opaqueModelText, model.Name)), nil
	}
	if !l.startDrawing() {
		return toolError(stillDrawingText), nil
	}
	defer l.stopDrawing()
	if l.imageGenerated() {
		return toolError(oneImagePerTurnText), nil
	}
	countCtx, cancelCount := context.WithTimeout(ctx, storeTimeout)
	drawn, err := l.s.d.LLM.ToolCallsToday(countCtx, call.Actor.ID, rules.GenerateImageTool)
	cancelCount()
	switch {
	case err != nil:
		return plugin.ToolReply{}, err
	case drawn >= dailyImages:
		return toolError(dailyImagesText), nil
	}
	sources, refusal, err := l.readImages(ctx, strings.FieldsFunc(args.Images, separatesIDs), port.MaxSourceImages, port.MaxSourceBytes, tooManySourcesText)
	if err != nil || refusal != "" {
		return toolError(refusal), err
	}
	drawCtx, cancelDraw := context.WithTimeout(ctx, imageTimeout)
	defer cancelDraw()
	image, cost, err := model.Generate(drawCtx, port.ImageRequest{Prompt: args.Prompt, AspectRatio: args.AspectRatio, Images: sources, Transparent: args.Transparent})
	if text := drawErrorText(err); text != "" {
		l.s.warn(ctx, l.workspace, "画图失败", err)
		return toolError(text), nil
	}
	if err != nil {
		return plugin.ToolReply{}, err
	}
	stored := imageKeyOf(image)
	reply := plugin.ToolReply{Text: fmt.Sprintf(imageDrawnText, rules.ImageID(stored)), CostMicroUSD: int64(cost)}
	contentType := "image/jpeg"
	if args.Transparent {
		contentType = "image/png"
	}
	if err := l.s.d.ImageStore.Put(ctx, stored, contentType, image); err != nil {
		l.s.warn(ctx, l.workspace, "保存画好的图片失败", err)
		// 图片已经画了，花费照样要记。
		reply.Text, reply.Error = "图片画好了，但是没有存下来，发不出去。请告诉用户稍后再试。", true
		return reply, nil
	}
	l.keepToolImage(rules.GenerateImageTool, call.Args, toolImage{imageKey: stored})
	return reply, nil
}

// 返回空字符串表示 err 不是这几种失败，由 execute 记日志。
func drawErrorText(err error) string {
	switch {
	case errors.Is(err, port.ErrInvalidKey):
		return "画图服务的 key 不能用，现在画不了。请告诉用户联系管理员。"
	case errors.Is(err, port.ErrQuota):
		return "画图服务的额度用完了，现在画不了。请告诉用户联系管理员。"
	case errors.Is(err, port.ErrRateLimited):
		return "画图太频繁，被画图服务限流了。请告诉用户稍后再试。"
	case errors.Is(err, port.ErrImageRefused):
		return "画图服务没有给出图片，可能是它的内容过滤拦下的，也可能是这次没有画成。"
	case errors.Is(err, context.DeadlineExceeded):
		return "画图超时了，这张图没有画出来。请告诉用户稍后再试。"
	}
	return ""
}

func separatesIDs(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune(",，、", r)
}

func (t *turn) imageGenerated() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generatedImage
}

// 一轮里同时只画一张，否则说不清回答带的是哪一张，而且一个人就能排满渲染服务的队列。
// 同一批里的由 runTools 拒绝，这里拒绝的是上一批超时以后还没有返回时再画的。
func (t *turn) startDrawing() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.drawing {
		return false
	}
	t.drawing = true
	return true
}

func (t *turn) stopDrawing() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.drawing = false
}

// imageKey 是随回答发给用户的图片的键，modelImage 是给模型看的图片。
type toolImage struct {
	imageKey   string
	modelImage *rules.Image
}

// 同一批里可以取好几个人的头像，所以按工具和参数对到各自的结果。
func (t *turn) keepToolImage(tool string, args json.RawMessage, p toolImage) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.toolImages == nil {
		t.toolImages = map[string]toolImage{}
	}
	t.toolImages[callKey(tool, args)] = p
	// 超时以后才画好的图不在结果里，也要算画过，否则这一轮会再画一张。
	t.generatedImage = t.generatedImage || tool == rules.GenerateImageTool
}

func (t *turn) toolImageOf(tool string, args json.RawMessage) toolImage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.toolImages[callKey(tool, args)]
}

// 一条消息最多回复几次，所以一次回答只带最后画的一张图。
func (t *turn) attachImages(results []rules.ToolResult) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range results {
		if r.ImageKey == "" {
			continue
		}
		t.answerImageKey = r.ImageKey
		t.generatedImage = t.generatedImage || r.Name == rules.GenerateImageTool
	}
}

func (t *turn) pendingImage() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.answerImageKey
}

func (t *turn) restoreImage(entries []rules.Entry) {
	for _, e := range entries {
		if e.Seq > t.turnSeq {
			t.attachImages(e.Results)
		}
	}
}
