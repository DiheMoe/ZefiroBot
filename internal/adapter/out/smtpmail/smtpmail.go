package smtpmail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

const (
	senderName = "ZefiroBot"
	// 465 端口一连上就是 TLS，别的端口先用明文，再用 STARTTLS 换成 TLS。
	implicitTLSPort = "465"
)

type Mailer struct{}

func (Mailer) SendAlerts(ctx context.Context, mailbox port.AlertMailbox, alerts []alertmail.Alert) error {
	host, smtpPort, err := net.SplitHostPort(mailbox.Addr)
	if err != nil {
		return fmt.Errorf("发信服务器的地址：%w", err)
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", mailbox.Addr)
	if err != nil {
		return fmt.Errorf("连接发信服务器：%w", err)
	}
	// net/smtp 不接收 ctx，所以把期限设在连接上。
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	config := &tls.Config{ServerName: host}
	if smtpPort == implicitTLSPort {
		conn = tls.Client(conn, config)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("连接发信服务器：%w", err)
	}
	defer func() { _ = client.Close() }()
	if smtpPort != implicitTLSPort {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(config); err != nil {
				return fmt.Errorf("和发信服务器建立加密连接：%w", err)
			}
		}
	}
	// 连接没有加密时 PlainAuth 返回错误，不会发出密码，只有本机地址例外。
	if err := client.Auth(smtp.PlainAuth("", mailbox.Username, mailbox.Password, host)); err != nil {
		return fmt.Errorf("登录发信服务器：%w", err)
	}
	if err := client.Mail(mailbox.Username); err != nil {
		return fmt.Errorf("发信服务器拒绝了发信邮箱：%w", err)
	}
	for _, r := range mailbox.Recipients {
		if err := client.Rcpt(r); err != nil {
			return fmt.Errorf("发信服务器拒绝了收件邮箱 %s：%w", r, err)
		}
	}
	if err := writeBody(client, compose(mailbox, alerts, time.Now())); err != nil {
		return fmt.Errorf("发信服务器拒绝了邮件：%w", err)
	}
	// 邮件这时已经收下，退出时出错不能算失败，否则 Alertmanager 会再发一封。
	_ = client.Quit()
	return nil
}

func writeBody(client *smtp.Client, message []byte) error {
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(message); err != nil {
		return err
	}
	return w.Close()
}

func compose(mailbox port.AlertMailbox, alerts []alertmail.Alert, now time.Time) []byte {
	var firing, resolved []alertmail.Alert
	for _, a := range alerts {
		if a.Resolved {
			resolved = append(resolved, a)
		} else {
			firing = append(firing, a)
		}
	}
	recipients := make([]string, len(mailbox.Recipients))
	for i, r := range mailbox.Recipients {
		recipients[i] = (&mail.Address{Address: r}).String()
	}
	_, domain, _ := strings.Cut(mailbox.Username, "@")

	var b bytes.Buffer
	header := func(name, value string) { fmt.Fprintf(&b, "%s: %s\r\n", name, value) }
	header("From", (&mail.Address{Name: senderName, Address: mailbox.Username}).String())
	header("To", strings.Join(recipients, ", "))
	header("Subject", mime.BEncoding.Encode("utf-8", subject(firing, resolved)))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", "<"+rand.Text()+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	body := quotedprintable.NewWriter(&b)
	writeSection(body, "告警", firing)
	writeSection(body, "已恢复", resolved)
	_ = body.Close()
	return b.Bytes()
}

func subject(firing, resolved []alertmail.Alert) string {
	kind, shown := "告警", firing
	if len(firing) == 0 {
		kind, shown = "已恢复", resolved
	}
	text := "[" + kind + "] " + shown[0].Summary
	if len(shown) > 1 {
		text += fmt.Sprintf("等 %d 条", len(shown))
	}
	return text
}

func writeSection(w io.Writer, title string, alerts []alertmail.Alert) {
	if len(alerts) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "%s\n\n", title)
	for _, a := range alerts {
		_, _ = fmt.Fprintf(w, "%s\n", a.Summary)
		if a.Description != "" {
			_, _ = fmt.Fprintf(w, "%s\n", a.Description)
		}
		_, _ = fmt.Fprintf(w, "开始于 %s\n\n", a.StartedAt.In(timezone.Beijing).Format("2006-01-02 15:04:05"))
	}
}
