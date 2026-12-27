package alertmanager

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/alertmail"
	alertmailrules "github.com/DiheMoe/ZefiroBot/internal/domain/alertmail"
)

const bodyLimit = 1 << 20

type notification struct {
	Alerts []struct {
		Status      string `json:"status"`
		Annotations struct {
			Summary     string `json:"summary"`
			Description string `json:"description"`
		} `json:"annotations"`
		StartsAt time.Time `json:"startsAt"`
	} `json:"alerts"`
}

func NewHandler(mail *alertmail.Service) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body notification
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bodyLimit)).Decode(&body); err != nil || len(body.Alerts) == 0 {
			http.Error(w, "请求格式有误", http.StatusBadRequest)
			return
		}
		alerts := make([]alertmailrules.Alert, len(body.Alerts))
		for i, a := range body.Alerts {
			alerts[i] = alertmailrules.Alert{
				Summary:     a.Annotations.Summary,
				Description: a.Annotations.Description,
				StartedAt:   a.StartsAt,
				Resolved:    a.Status == "resolved",
			}
		}
		// Alertmanager 只在收到 5xx 时重试，并且把响应体写进它自己的日志。
		if err := mail.Deliver(r.Context(), alerts); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
	})
}
