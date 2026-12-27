package plugincall

import (
	"bytes"
	"context"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (s *Service) attachmentsOf(sources []string) []plugin.ImageAttachment {
	images := make([]plugin.ImageAttachment, len(sources))
	for i, source := range sources {
		images[i].Fetch = func(ctx context.Context, maxBytes int) (plugin.Image, error) {
			data, err := s.d.Attachments.Download(ctx, source, maxBytes)
			if err != nil {
				return plugin.Image{}, err
			}
			contentType, ok := imageType(data)
			if !ok {
				return plugin.Image{}, plugin.ErrUnsupportedImage
			}
			return plugin.Image{ContentType: contentType, Data: data}, nil
		}
	}
	return images
}

func imageType(data []byte) (string, bool) {
	for _, format := range []struct{ prefix, contentType string }{
		{"\x89PNG\r\n\x1a\n", "image/png"},
		{"\xff\xd8\xff", "image/jpeg"},
		{"GIF87a", "image/gif"},
		{"GIF89a", "image/gif"},
	} {
		if bytes.HasPrefix(data, []byte(format.prefix)) {
			return format.contentType, true
		}
	}
	return "", false
}
