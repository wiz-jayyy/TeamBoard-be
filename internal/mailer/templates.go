package mailer

import (
	"bytes"
	"fmt"
	"html/template"
	"time"
)

// html/template escapes every value, so user-provided names can't inject HTML.
var layout = template.Must(template.New("email").Parse(`<!doctype html>
<html><body style="font-family:system-ui,sans-serif;background:#f6f7f9;padding:24px">
<div style="max-width:520px;margin:auto;background:#fff;border-radius:8px;padding:32px">
  <h2 style="margin-top:0">{{.Title}}</h2>
  <p>{{.Body}}</p>
  {{if .ButtonURL}}<p><a href="{{.ButtonURL}}" style="display:inline-block;background:#111827;color:#fff;padding:10px 18px;border-radius:6px;text-decoration:none">{{.ButtonText}}</a></p>
  <p style="color:#6b7280;font-size:13px">Or open this link: {{.ButtonURL}}</p>{{end}}
  <p style="color:#9ca3af;font-size:12px">TeamBoard</p>
</div></body></html>`))

type content struct {
	Title, Body, ButtonText, ButtonURL string
}

func render(to, subject string, c content) Message {
	var buf bytes.Buffer
	_ = layout.Execute(&buf, c)
	text := c.Body
	if c.ButtonURL != "" {
		text += "\n\n" + c.ButtonText + ": " + c.ButtonURL
	}
	return Message{To: to, Subject: subject, Text: text, HTML: buf.String()}
}

func VerifyEmail(to, name, link string) Message {
	return render(to, "Verify your TeamBoard email", content{
		Title:      "Welcome, " + name + "!",
		Body:       "Please confirm your email address. The link is valid for 24 hours.",
		ButtonText: "Verify email", ButtonURL: link,
	})
}

func ResetPassword(to, link string) Message {
	return render(to, "Reset your TeamBoard password", content{
		Title:      "Reset your password",
		Body:       "Someone asked to reset your password. If it wasn't you, ignore this email. The link is valid for 1 hour.",
		ButtonText: "Choose a new password", ButtonURL: link,
	})
}

func Invitation(to, inviter, workspace, role, link string) Message {
	return render(to, fmt.Sprintf("%s invited you to %s on TeamBoard", inviter, workspace), content{
		Title:      "You're invited!",
		Body:       fmt.Sprintf("%s invited you to join the workspace \"%s\" as %s. The invitation is valid for 7 days.", inviter, workspace, role),
		ButtonText: "Accept invitation", ButtonURL: link,
	})
}

func DueReminder(to, cardTitle string, due time.Time, link string) Message {
	return render(to, "Due soon: "+cardTitle, content{
		Title:      "A card assigned to you is due soon",
		Body:       fmt.Sprintf("\"%s\" is due on %s (UTC).", cardTitle, due.UTC().Format("Mon 2 Jan 2006, 15:04")),
		ButtonText: "Open card", ButtonURL: link,
	})
}
