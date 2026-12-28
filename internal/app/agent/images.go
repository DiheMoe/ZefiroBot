package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// ImageKeyPrefix 开头的键写入 ImageRetentionDays 天以后由 bucket 的生命周期规则删掉，规则由 migrate 设置。
const (
	ImageKeyPrefix     = "images/"
	ImageRetentionDays = 7
	maxImageDownload   = 20 << 20
	// 收图片时持有这个工作区的租约，超过这么久剩下的图片按读不了处理，否则别人的问题都要等着。
	imageBatchTimeout = 30 * time.Second
)

const (
	noSuchImageText   = "没有这张图片。编号要照抄，没有编号的图片用不了。用户最近发来的那张也可以写 " + plugin.LatestImage + "。"
	expiredImageText  = "这张图片已经过期删掉了，用不了。"
	imageTooLargeText = "这张图片太大，用不了。"
)

// 每条消息的图片上限先给它自己的图片和它引用的图片，所以从群聊记录挪进来的图片最后处理。
// chatIDs 是读出的全部群聊记录，包括挪走图片以后去掉的那些，提交这一轮时一起删掉。
func (h *leaseHolder) receive(ctx context.Context, model llm.ResolvedModel, inputs []rules.Message) (_, chat []rules.Message, chatIDs []int64) {
	imagesCtx, cancel := context.WithTimeout(ctx, imageBatchTimeout)
	defer cancel()
	inputs = h.storeImages(imagesCtx, model, inputs)
	if h.workspace.Kind == plugin.Group {
		readCtx, cancelRead := context.WithTimeout(ctx, storeTimeout)
		records, err := h.s.d.ChatRecords.Chat(readCtx, h.workspace)
		cancelRead()
		if err != nil {
			h.s.warn(ctx, h.workspace, "读取群聊记录失败", err)
		}
		chat, chatIDs = make([]rules.Message, len(records)), make([]int64, len(records))
		for i, c := range records {
			chat[i], chatIDs[i] = c.Message, c.ID
		}
		inputs, chat = rules.AttachRecentImages(inputs, chat)
		inputs = h.storeImages(imagesCtx, model, inputs)
	}
	return inputs, chat, chatIDs
}

func (h *leaseHolder) storeImages(ctx context.Context, model llm.ResolvedModel, inputs []rules.Message) []rules.Message {
	inputs = slices.Clone(inputs)
	for i := range inputs {
		m := &inputs[i]
		tried := 0
		for _, img := range m.AllImages() {
			if img.Key != "" || img.Skipped == rules.SkippedUnreadable {
				tried++
			}
		}
		store := func(images []rules.Image) []rules.Image {
			images = slices.Clone(images)
			for j, img := range images {
				switch {
				case img.DownloadURL == "":
				case h.s.d.ImageStore == nil:
					images[j] = rules.Image{Skipped: rules.SkippedDisabled}
				case model.ImageInput == rules.ImagesUnsupported:
					images[j] = rules.Image{Skipped: rules.SkippedUnsupported}
				case tried == rules.MaxImages:
					images[j] = rules.Image{Skipped: rules.SkippedOverLimit}
				default:
					tried++
					images[j] = h.storeImage(ctx, img.DownloadURL)
				}
			}
			return images
		}
		m.Images = store(m.Images)
		if m.Quote != nil {
			q := *m.Quote
			q.Images = store(q.Images)
			m.Quote = &q
		}
	}
	return inputs
}

// 键是图片内容的哈希，同一张图片只存一份，重新写入时它的过期时间从头算起。
func imageKeyOf(data []byte) string {
	sum := sha256.Sum256(data)
	return ImageKeyPrefix + hex.EncodeToString(sum[:])
}

func (h *leaseHolder) storeImage(ctx context.Context, source string) rules.Image {
	data, err := h.s.d.Attachments.Download(ctx, source, maxImageDownload)
	var image rules.Image
	if err == nil {
		image, err = h.storeFitted(ctx, data)
	}
	if err != nil {
		h.s.warn(ctx, h.workspace, "收下图片失败，模型看不到它", err)
		return rules.Image{Skipped: rules.SkippedUnreadable}
	}
	return image
}

func (h *leaseHolder) storeFitted(ctx context.Context, data []byte) (rules.Image, error) {
	fitted, err := h.s.d.ImageFitter.Fit(ctx, data, rules.ImageMaxSide)
	if err != nil {
		return rules.Image{}, err
	}
	key := imageKeyOf(fitted.Data)
	if err := h.s.d.ImageStore.Put(ctx, key, fitted.ContentType, fitted.Data); err != nil {
		return rules.Image{}, err
	}
	return rules.Image{Key: key, ContentType: fitted.ContentType, Width: fitted.Width, Height: fitted.Height}, nil
}

// 对象存储连不上时剩下的图片不再一张张地等，也算读不出来。
func (l *loop) loadImages(ctx context.Context, msgs []rules.ModelMessage) []string {
	var lost []string
	unreachable := false
	for _, key := range imageKeys(msgs) {
		if _, ok := l.imageData[key]; ok {
			continue
		}
		if unreachable {
			lost = append(lost, key)
			continue
		}
		data, err := l.s.d.ImageStore.Get(ctx, key)
		if err != nil {
			l.s.warn(ctx, l.workspace, "读不出交给模型的图片，把它和之前的图片都换成说明", err)
			unreachable = !errors.Is(err, port.ErrNotFound)
			lost = append(lost, key)
			continue
		}
		if l.imageData == nil {
			l.imageData = map[string][]byte{}
		}
		l.imageData[key] = data
	}
	return lost
}

func imageKeys(msgs []rules.ModelMessage) []string {
	var keys []string
	for _, m := range msgs {
		for _, p := range m.User {
			if p.Image != nil && !slices.Contains(keys, p.Image.Key) {
				keys = append(keys, p.Image.Key)
			}
		}
	}
	return keys
}

// 服务商解不开或者嫌太大的图片留在上下文里的话，之后的每一轮都会被拒收。
// 只换一次，而且只在服务商拒收了请求时换，key 失效这类和请求内容无关的错误换了也没用，图片却再也回不来。
func (l *loop) dropRejectedImages(ctx context.Context, req port.LLMRequest, err error) bool {
	if !errors.Is(err, port.ErrRejected) || l.imagesDropped {
		return false
	}
	keys := imageKeys(req.Messages)
	if keys == nil {
		return false
	}
	dropped := rules.DropImages(l.entries, keys)
	if aerr := l.append(ctx, rules.Entry{Start: &dropped}); aerr != nil {
		l.s.warn(ctx, l.workspace, "把被拒收的图片换成占位失败", aerr)
		return false
	}
	l.imagesDropped = true
	l.s.warn(ctx, l.workspace, "服务商拒收了带图片的请求，把图片换成占位再试一次", err)
	return true
}

func (l *loop) readImage(ctx context.Context, key string) (image []byte, refusal string, err error) {
	image, err = l.s.d.ImageStore.Get(ctx, key)
	if errors.Is(err, port.ErrNotFound) {
		return nil, expiredImageText, nil
	}
	return image, "", err
}

// tooMany 是张数或者总大小超过上限时给模型的说明。
func (l *loop) readImages(ctx context.Context, ids []string, maxCount, maxBytes int, tooMany string) (images [][]byte, refusal string, err error) {
	if len(ids) > maxCount {
		return nil, tooMany, nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	size := 0
	for _, id := range ids {
		key, ok := l.imageKey(id)
		if !ok {
			return nil, noSuchImageText, nil
		}
		image, refusal, err := l.readImage(ctx, key)
		if err != nil || refusal != "" {
			return nil, refusal, err
		}
		if size += len(image); size > maxBytes {
			return nil, tooMany, nil
		}
		images = append(images, image)
	}
	return images, "", nil
}

func (l *loop) imageForPlugin(ctx context.Context, id string) (plugin.Image, string, error) {
	images, problem, err := l.readImages(ctx, []string{id}, 1, port.MaxSourceBytes, imageTooLargeText)
	if err != nil || problem != "" {
		return plugin.Image{}, problem, err
	}
	image := plugin.Image{ContentType: "image/jpeg", Data: images[0]}
	if imageExt(image.Data) == ".png" {
		image.ContentType = "image/png"
	}
	return image, "", nil
}

func (l *loop) imageKey(id string) (string, bool) {
	l.segment.mu.Lock()
	defer l.segment.mu.Unlock()
	id = strings.TrimSpace(id)
	if id == plugin.LatestImage {
		return rules.LatestUserImage(l.entries, l.speakers)
	}
	return rules.FindImage(l.entries, id)
}
