package qq

import (
	"strings"

	"github.com/DiheMoe/ZerinoBot/event"
)

func imageURLs(attachments []event.Attachment) []string {
	var urls []string
	for _, a := range attachments {
		if strings.HasPrefix(a.ContentType, "image/") {
			urls = append(urls, a.URL)
		}
	}
	return urls
}

func imageFileName(contentType string) string {
	switch contentType {
	case "image/jpeg":
		return "image.jpg"
	case "image/gif":
		return "image.gif"
	}
	return "image.png"
}
