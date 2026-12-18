//go:build !js && !wasip1

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
)

const smtpSendTimeout = 15 * time.Second

var requiredMailTemplates = []string{accounts.MailVerifyEmail, accounts.MailPasswordReset}

var defaultMailTemplates = map[string]map[string]string{
	"en": {
		accounts.MailVerifyEmail:   "Subject: Verify your email address\n\nEnter this code to verify your email address:\n\n{{.code}}\n\nThis code expires in {{.ttl}} ({{.expires}}).\nIf you did not request this email, you can ignore it.\n",
		accounts.MailPasswordReset: "Subject: Reset your password\n\nEnter this code to reset your password:\n\n{{.code}}\n\nThis code expires in {{.ttl}} ({{.expires}}).\nIf you did not request a password reset, you can ignore it.\n",
	},
	"zh": {
		accounts.MailVerifyEmail:   "Subject: 验证你的电子邮箱\n\n请输入以下验证码完成邮箱验证：\n\n{{.code}}\n\n验证码将在 {{.ttl}} 后过期（{{.expires}}）。\n如果这不是你的操作，请忽略此邮件。\n",
		accounts.MailPasswordReset: "Subject: 重置你的密码\n\n请输入以下验证码重置密码：\n\n{{.code}}\n\n验证码将在 {{.ttl}} 后过期（{{.expires}}）。\n如果这不是你的操作，请忽略此邮件。\n",
	},
}

type parsedMailTemplate struct {
	subject *template.Template
	body    *template.Template
}

type mailTemplateSet struct {
	defaultLocale string
	templates     map[string]map[string]*parsedMailTemplate // locale ("" for root) -> template name -> parsed
}

func loadMailTemplates(dir, defaultLocale string, explicitDir bool) (*mailTemplateSet, error) {
	if defaultLocale == "" {
		defaultLocale = accounts.DefaultMailLocale
	}
	set := &mailTemplateSet{
		defaultLocale: normalizeLocaleKey(defaultLocale),
		templates:     map[string]map[string]*parsedMailTemplate{},
	}
	loadBuiltins := func() error {
		for loc, byName := range defaultMailTemplates {
			for name, raw := range byName {
				if err := set.add(loc, name, raw); err != nil {
					return err
				}
			}
		}
		return nil
	}

	info, err := os.Stat(dir)
	switch {
	case err == nil:
		if !info.IsDir() {
			return nil, fmt.Errorf("mail templates %s is not a directory", dir)
		}
		if !explicitDir {
			if err := loadBuiltins(); err != nil {
				return nil, err
			}
		}
		if err := set.loadDir(dir); err != nil {
			return nil, err
		}
	case errors.Is(err, fs.ErrNotExist) && !explicitDir:
		if err := loadBuiltins(); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("mail templates %s: %w", dir, err)
	}

	for _, name := range requiredMailTemplates {
		if set.resolve(set.defaultLocale, name) == nil {
			return nil, fmt.Errorf("mail templates: missing required template %q for defaultLocale %q in %s", name, defaultLocale, dir)
		}
	}
	return set, nil
}

func (s *mailTemplateSet) loadDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("mail templates %s: %w", dir, err)
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			locale := normalizeLocaleKey(entry.Name())
			subEntries, err := os.ReadDir(path)
			if err != nil {
				return fmt.Errorf("mail templates %s: %w", path, err)
			}
			for _, sub := range subEntries {
				if sub.IsDir() || !strings.HasSuffix(sub.Name(), ".txt") {
					continue
				}
				name := strings.TrimSuffix(sub.Name(), ".txt")
				data, err := os.ReadFile(filepath.Join(path, sub.Name()))
				if err != nil {
					return fmt.Errorf("mail template %s: %w", filepath.Join(path, sub.Name()), err)
				}
				if err := s.add(locale, name, string(data)); err != nil {
					return fmt.Errorf("mail template %s: %w", filepath.Join(path, sub.Name()), err)
				}
			}
			continue
		}
		if !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".txt")
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("mail template %s: %w", path, err)
		}
		if err := s.add("", name, string(data)); err != nil {
			return fmt.Errorf("mail template %s: %w", path, err)
		}
	}
	return nil
}

func (s *mailTemplateSet) add(locale, name, raw string) error {
	tmpl, err := parseMailTemplate(name, raw)
	if err != nil {
		return err
	}
	if s.templates[locale] == nil {
		s.templates[locale] = map[string]*parsedMailTemplate{}
	}
	s.templates[locale][name] = tmpl
	return nil
}

func parseMailTemplate(name, raw string) (*parsedMailTemplate, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	head, body, ok := strings.Cut(normalized, "\n\n")
	if !ok {
		return nil, errors.New("expected 'Subject: ...' followed by a blank line and body")
	}
	subjectLine, ok := strings.CutPrefix(head, "Subject:")
	if !ok {
		return nil, errors.New("first line must start with 'Subject:'")
	}
	subjectLine = strings.TrimSpace(subjectLine)
	if subjectLine == "" || strings.ContainsAny(subjectLine, "\r\n") {
		return nil, errors.New("subject must be a single non-empty line")
	}
	subjTmpl, err := template.New(name + ":subject").Option("missingkey=error").Parse(subjectLine)
	if err != nil {
		return nil, fmt.Errorf("subject template: %w", err)
	}
	bodyTmpl, err := template.New(name + ":body").Option("missingkey=error").Parse(body)
	if err != nil {
		return nil, fmt.Errorf("body template: %w", err)
	}
	return &parsedMailTemplate{subject: subjTmpl, body: bodyTmpl}, nil
}

func (s *mailTemplateSet) resolve(locale, name string) *parsedMailTemplate {
	candidates := localeCandidates(locale)
	for _, loc := range candidates {
		if t := s.templates[loc][name]; t != nil {
			return t
		}
	}
	for _, loc := range localeCandidates(s.defaultLocale) {
		if t := s.templates[loc][name]; t != nil {
			return t
		}
	}
	if t := s.templates[""][name]; t != nil {
		return t
	}
	return nil
}

func (s *mailTemplateSet) render(name string, data map[string]string) (subject, body string, err error) {
	tmpl := s.resolve(data["locale"], name)
	if tmpl == nil {
		return "", "", fmt.Errorf("accountsd: unknown mail template %q", name)
	}
	renderData := make(map[string]string, len(data))
	for k, v := range data {
		if k == "locale" {
			continue
		}
		renderData[k] = v
	}
	var subjBuf bytes.Buffer
	if err := tmpl.subject.Execute(&subjBuf, renderData); err != nil {
		return "", "", fmt.Errorf("accountsd: render %s subject: %w", name, err)
	}
	subject = strings.TrimSpace(subjBuf.String())
	if subject == "" || strings.ContainsAny(subject, "\r\n\x00") {
		return "", "", fmt.Errorf("accountsd: rendered %s subject is invalid", name)
	}
	var bodyBuf bytes.Buffer
	if err := tmpl.body.Execute(&bodyBuf, renderData); err != nil {
		return "", "", fmt.Errorf("accountsd: render %s body: %w", name, err)
	}
	return subject, bodyBuf.String(), nil
}

func normalizeLocaleKey(loc string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(loc), "_", "-"))
}

func localeCandidates(loc string) []string {
	loc = normalizeLocaleKey(loc)
	if loc == "" {
		return nil
	}
	out := []string{loc}
	if lang, _, ok := strings.Cut(loc, "-"); ok && lang != "" {
		out = append(out, lang)
	}
	return out
}

type smtpMailer struct {
	host      string
	port      int
	username  string
	password  string
	tlsMode   string
	fromHdr   string
	fromAddr  string
	templates *mailTemplateSet
	tlsConfig *tls.Config // optional override for tests
	now       func() time.Time
}

func newSMTPMailer(cfg *accounts.MailConfig, configDir string, log *slog.Logger) (*smtpMailer, error) {
	if cfg == nil || cfg.SMTP == nil {
		return nil, nil
	}
	if strings.ContainsAny(cfg.From, "\r\n\x00") {
		return nil, errors.New("mail.from: contains control characters")
	}
	parsedFrom, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return nil, fmt.Errorf("mail.from: %w", err)
	}
	if strings.ContainsAny(parsedFrom.Address, "\r\n\x00") || strings.ContainsAny(parsedFrom.Name, "\r\n\x00") {
		return nil, errors.New("mail.from: contains control characters")
	}
	fromHdr := parsedFrom.Address
	if parsedFrom.Name != "" {
		fromHdr = parsedFrom.String()
	}
	port := cfg.SMTP.Port
	if port == 0 {
		port = accounts.DefaultSMTPPort
	}
	tlsMode := cfg.SMTP.TLS
	if tlsMode == "" {
		tlsMode = "starttls"
	}
	password := ""
	if cfg.SMTP.Username != "" {
		envName := cfg.SMTP.PasswordEnv
		if envName == "" {
			envName = accounts.DefaultSMTPPasswordEnv
		}
		password = os.Getenv(envName)
		if password == "" {
			return nil, fmt.Errorf("mail.smtp.username needs $%s", envName)
		}
	}
	templatesDir := cfg.Templates
	explicitDir := templatesDir != ""
	if !explicitDir {
		templatesDir = filepath.Join(configDir, "mail")
	} else if !filepath.IsAbs(templatesDir) {
		templatesDir = filepath.Join(configDir, templatesDir)
	}
	templates, err := loadMailTemplates(templatesDir, cfg.DefaultLocale, explicitDir)
	if err != nil {
		return nil, err
	}
	if tlsMode == "none" && !isLoopbackHost(cfg.SMTP.Host) && log != nil {
		log.Warn("accountsd: SMTP is configured with tls: none for a non-loopback host; verification and reset codes will travel in cleartext", "host", cfg.SMTP.Host)
	}
	return &smtpMailer{
		host:      cfg.SMTP.Host,
		port:      port,
		username:  cfg.SMTP.Username,
		password:  password,
		tlsMode:   tlsMode,
		fromHdr:   fromHdr,
		fromAddr:  parsedFrom.Address,
		templates: templates,
		now:       time.Now,
	}, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (m *smtpMailer) Send(ctx context.Context, to, tmplName string, data map[string]string) error {
	if strings.ContainsAny(to, "\r\n\x00") {
		return errors.New("accountsd: invalid recipient address")
	}
	parsedTo, err := mail.ParseAddress(to)
	if err != nil || parsedTo.Name != "" || parsedTo.Address != to {
		return errors.New("accountsd: invalid recipient address")
	}
	subject, body, err := m.templates.render(tmplName, data)
	if err != nil {
		return err
	}
	msg := formatSMTPMessage(m.fromHdr, parsedTo.Address, subject, body, m.now())

	sendCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		sendCtx, cancel = context.WithTimeout(ctx, smtpSendTimeout)
		defer cancel()
	}
	addr := net.JoinHostPort(m.host, strconv.Itoa(m.port))
	tlsCfg := m.tlsConfig
	if tlsCfg == nil {
		tlsCfg = &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12}
	}

	var conn net.Conn
	if m.tlsMode == "tls" {
		conn, err = (&tls.Dialer{Config: tlsCfg}).DialContext(sendCtx, "tcp", addr)
	} else {
		conn, err = (&net.Dialer{}).DialContext(sendCtx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	if deadline, ok := sendCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(sendCtx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	client, err := smtp.NewClient(conn, m.host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp client: %w", err)
	}
	defer func() { _ = client.Close() }()

	if m.tlsMode == "starttls" {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			return errors.New("smtp server does not support STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if m.username != "" {
		auth := smtp.PlainAuth("", m.username, m.password, m.host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(m.fromAddr); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(parsedTo.Address); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := wc.Write(msg); err != nil {
		_ = wc.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("smtp finish data: %w", err)
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("smtp quit: %w", err)
	}
	return nil
}

func formatSMTPMessage(from, to, subject, body string, now time.Time) []byte {
	encodedSubject := encodeHeader(subject)
	crlfBody := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	var b bytes.Buffer
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + encodedSubject + "\r\n")
	b.WriteString("Date: " + now.UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(crlfBody)
	if !strings.HasSuffix(crlfBody, "\r\n") {
		b.WriteString("\r\n")
	}
	return b.Bytes()
}

func encodeHeader(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}
