//go:build !js && !wasip1

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
)

type capturedSMTP struct {
	from     string
	to       string
	auth     string
	data     string
	usedTLS  bool
	startTLS bool
}

type mockSMTPServer struct {
	addr      string
	port      int
	tlsConfig *tls.Config
	clientTLS *tls.Config
	mu        sync.Mutex
	messages  []capturedSMTP
	ln        net.Listener
	wg        sync.WaitGroup
}

func startMockSMTP(t *testing.T, mode string) *mockSMTPServer {
	t.Helper()
	serverTLS, clientTLS := selfSignedLocalhostTLS(t)
	var ln net.Listener
	var err error
	if mode == "tls" {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	s := &mockSMTPServer{
		addr:      ln.Addr().String(),
		port:      port,
		tlsConfig: serverTLS,
		clientTLS: clientTLS,
		ln:        ln,
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.handleConn(conn, mode)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *mockSMTPServer) handleConn(conn net.Conn, mode string) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)
	write := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
	write("220 localhost ESMTP")

	msg := capturedSMTP{usedTLS: mode == "tls"}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO "):
			write("250-localhost")
			if mode == "starttls" && !msg.usedTLS {
				write("250-STARTTLS")
			}
			write("250 AUTH PLAIN")
		case upper == "STARTTLS" && mode == "starttls":
			write("220 Ready to start TLS")
			tlsConn := tls.Server(conn, s.tlsConfig)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			r = bufio.NewReader(conn)
			msg.usedTLS = true
			msg.startTLS = true
		case strings.HasPrefix(upper, "AUTH PLAIN "):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN "):]))
			msg.auth = string(raw)
			write("235 Authentication succeeded")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			msg.from = strings.TrimSpace(line[len("MAIL FROM:"):])
			write("250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			msg.to = strings.TrimSpace(line[len("RCPT TO:"):])
			write("250 OK")
		case upper == "DATA":
			write("354 End data with <CR><LF>.<CR><LF>")
			var body strings.Builder
			for {
				dl, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(dl, "\r\n") == "." {
					break
				}
				body.WriteString(dl)
			}
			msg.data = body.String()
			s.mu.Lock()
			s.messages = append(s.messages, msg)
			s.mu.Unlock()
			write("250 OK")
		case upper == "QUIT":
			write("221 Bye")
			return
		default:
			write("500 Unknown command")
		}
	}
}

func (s *mockSMTPServer) last() (capturedSMTP, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.messages) == 0 {
		return capturedSMTP{}, false
	}
	return s.messages[len(s.messages)-1], true
}

func selfSignedLocalhostTLS(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	pool := x509.NewCertPool()
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool.AddCert(parsed)
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		&tls.Config{RootCAs: pool, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12}
}

func TestSMTPMailerModesAuthAndTemplates(t *testing.T) {
	dir := t.TempDir()
	// Custom template files for en and zh under configDir/templates.
	for rel, content := range map[string]string{
		"templates/en/verify_email.txt":   "Subject: Verify {{.issuer}}\n\nCode: {{.code}} ({{.ttl}})\n",
		"templates/en/password_reset.txt": "Subject: Reset {{.issuer}}\n\nReset: {{.code}}\n",
		"templates/zh/verify_email.txt":   "Subject: 验证邮箱 {{.issuer}}\n\n验证码：{{.code}}（{{.ttl}}）\n",
		"templates/zh/password_reset.txt": "Subject: 重置密码 {{.issuer}}\n\n重置码：{{.code}}\n",
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, mode := range []string{"starttls", "tls", "none"} {
		t.Run(mode, func(t *testing.T) {
			srv := startMockSMTP(t, mode)
			t.Setenv("TEST_SMTP_PASS", "s3cret-smtp-pass")
			mailCfg := &accounts.MailConfig{
				From:          "My Game <noreply@example.com>",
				Templates:     "templates",
				DefaultLocale: "en",
				SMTP: &accounts.SMTPConfig{
					Host:        "127.0.0.1",
					Port:        srv.port,
					Username:    "mailer",
					PasswordEnv: "TEST_SMTP_PASS",
					TLS:         mode,
				},
			}
			// For tls: none, net/smtp.PlainAuth refuses auth on non-"localhost" names unless host is "localhost".
			if mode == "none" {
				mailCfg.SMTP.Host = "localhost"
			}
			m, err := newSMTPMailer(mailCfg, dir, nil)
			if err != nil {
				t.Fatalf("newSMTPMailer: %v", err)
			}
			m.tlsConfig = srv.clientTLS
			if mode == "none" {
				m.tlsConfig = nil
			}
			data := map[string]string{
				"code":    "abc.secret123",
				"expires": "2026-12-01T12:15:00Z",
				"ttl":     "15m",
				"issuer":  "https://accounts.example.com",
				"locale":  "zh-CN",
			}
			if err := m.Send(context.Background(), "ada@example.com", accounts.MailVerifyEmail, data); err != nil {
				t.Fatalf("Send: %v", err)
			}
			got, ok := srv.last()
			if !ok {
				t.Fatal("mock SMTP server received no message")
			}
			if got.from != "<noreply@example.com>" || got.to != "<ada@example.com>" {
				t.Fatalf("envelope = from %q to %q", got.from, got.to)
			}
			if got.auth != "\x00mailer\x00s3cret-smtp-pass" {
				t.Fatalf("auth = %q", got.auth)
			}
			if mode == "starttls" && !got.startTLS {
				t.Fatal("expected STARTTLS upgrade")
			}
			if mode == "tls" && !got.usedTLS {
				t.Fatal("expected implicit TLS")
			}
			// Chinese template was chosen for zh-CN, Subject was RFC 2047 Q-encoded, and body carries the code.
			if !strings.Contains(got.data, "验证码：abc.secret123（15m）") {
				t.Fatalf("body missing zh template output:\n%s", got.data)
			}
			wantEncodedSubj := mime.QEncoding.Encode("utf-8", "验证邮箱 https://accounts.example.com")
			if !strings.Contains(got.data, "Subject: "+wantEncodedSubj+"\r\n") {
				t.Fatalf("subject not RFC 2047 encoded:\n%s", got.data)
			}

			// Fallback to defaultLocale for unknown locale.
			data["locale"] = "fr-FR"
			if err := m.Send(context.Background(), "ada@example.com", accounts.MailPasswordReset, data); err != nil {
				t.Fatalf("Send(fallback): %v", err)
			}
			got, _ = srv.last()
			if !strings.Contains(got.data, "Reset: abc.secret123") || !strings.Contains(got.data, "Subject: Reset https://accounts.example.com\r\n") {
				t.Fatalf("fallback template mismatch:\n%s", got.data)
			}

			// Header injection via recipient or rendered subject is refused.
			if err := m.Send(context.Background(), "ada@example.com\r\nBcc: evil@example.com", accounts.MailVerifyEmail, data); err == nil {
				t.Fatal("accepted recipient with CRLF")
			}
			badData := map[string]string{"code": "x", "expires": "x", "ttl": "1m", "issuer": "ok\r\nBcc: evil@example.com"}
			if err := m.Send(context.Background(), "ada@example.com", accounts.MailVerifyEmail, badData); err == nil {
				t.Fatal("accepted subject with CRLF")
			}
		})
	}
}

func TestSMTPMailerStartupValidation(t *testing.T) {
	dir := t.TempDir()

	// Missing password env var when username is set.
	t.Setenv("MISSING_SMTP_PASS", "")
	_, err := newSMTPMailer(&accounts.MailConfig{
		From: "noreply@example.com",
		SMTP: &accounts.SMTPConfig{Host: "127.0.0.1", Username: "mailer", PasswordEnv: "MISSING_SMTP_PASS", TLS: "none"},
	}, dir, nil)
	if err == nil || !strings.Contains(err.Error(), "MISSING_SMTP_PASS") {
		t.Fatalf("missing password env = %v", err)
	}

	// Missing explicit templates directory.
	_, err = newSMTPMailer(&accounts.MailConfig{
		From:      "noreply@example.com",
		Templates: "does-not-exist",
		SMTP:      &accounts.SMTPConfig{Host: "127.0.0.1", TLS: "none"},
	}, dir, nil)
	if err == nil {
		t.Fatal("missing explicit templates dir succeeded")
	}

	// Broken template syntax.
	badDir := filepath.Join(dir, "badtmpl")
	if err := os.MkdirAll(filepath.Join(badDir, "en"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "en", "verify_email.txt"), []byte("NoSubjectHeader"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = newSMTPMailer(&accounts.MailConfig{
		From:      "noreply@example.com",
		Templates: badDir,
		SMTP:      &accounts.SMTPConfig{Host: "127.0.0.1", TLS: "none"},
	}, dir, nil)
	if err == nil {
		t.Fatal("malformed template succeeded")
	}
}

func TestServeDeliversVerificationAndResetMailOverSMTP(t *testing.T) {
	srv := startMockSMTP(t, "none")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "accounts.yaml")
	keyPath := filepath.Join(dir, "key.pem")
	keysPath := filepath.Join(dir, "keys.yaml")
	dbPath := filepath.Join(dir, "accounts.db")

	cfg := accounts.DefaultConfig("https://accounts.example.com", "my-game")
	cfg.Password.Argon2id = accounts.Argon2Params{Time: 1, MemoryKiB: 64, Threads: 1}
	cfg.RequireVerifiedEmail = true
	cfg.Mail = &accounts.MailConfig{
		From: "noreply@example.com",
		SMTP: &accounts.SMTPConfig{
			Host: "127.0.0.1",
			Port: srv.port,
			TLS:  "none",
		},
	}
	cfgData, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, cfgData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"genkey", "-config", cfgPath, "-key", keyPath, "-keyset", keysPath}, io.Discard); err != nil {
		t.Fatal(err)
	}

	// Pick a free port for accountsd serve.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "-config", cfgPath, "-key", keyPath, "-keyset", keysPath, "-sqlite", dbPath, "-addr", addr}, io.Discard)
	}()

	base := "http://" + addr
	// Wait for listener readiness.
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(base + "/v1/keys")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("accountsd did not become ready in time")
		}
		time.Sleep(15 * time.Millisecond)
	}

	post := func(path, bearer, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		return resp
	}

	// Register, request email verification, extract code from SMTP message, verify, and sign in.
	resp := post("/v1/register", "", `{"email":"ada@example.com","password":"initial password 1"}`)
	var creds struct {
		Session string `json:"session"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&creds); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("register = %d, %v", resp.StatusCode, err)
	}
	_ = resp.Body.Close()

	resp = post("/v1/refresh", "", `{"session":"`+creds.Session+`","audience":"accounts"}`)
	var self struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&self); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh = %d, %v", resp.StatusCode, err)
	}
	_ = resp.Body.Close()

	resp = post("/v1/me/email/verify/request", self.Token, `{}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("verify/request = %d", resp.StatusCode)
	}
	msg, ok := srv.last()
	if !ok {
		t.Fatal("no verification email delivered")
	}
	code := extractCodeFromBody(t, msg.data)
	resp = post("/v1/me/email/verify", "", `{"code":"`+code+`"}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("verify = %d", resp.StatusCode)
	}

	// Sign-in now works (RequireVerifiedEmail is satisfied).
	resp = post("/v1/signin/email", "", `{"email":"ada@example.com","password":"initial password 1"}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("signin after verify = %d", resp.StatusCode)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve exit = %v", err)
	}
}

func TestSMTPMailerFromEncodingCRLFAndCancel(t *testing.T) {
	dir := t.TempDir()
	// newSMTPMailer rejects CRLF/folded-whitespace header injection directly even when Config.Validate is bypassed.
	for _, badFrom := range []string{
		"noreply@example.com\r\nBcc: evil@example.com",
		"\"Name\r\n Bcc: evil@example.com\" <noreply@example.com>",
		"noreply@example.com\x00",
	} {
		if _, err := newSMTPMailer(&accounts.MailConfig{
			From: badFrom,
			SMTP: &accounts.SMTPConfig{Host: "127.0.0.1", TLS: "none"},
		}, dir, nil); err == nil {
			t.Fatalf("newSMTPMailer accepted malformed From %q", badFrom)
		}
	}

	// Non-ASCII display name in From is RFC 2047 encoded on the wire.
	srv := startMockSMTP(t, "none")
	m, err := newSMTPMailer(&accounts.MailConfig{
		From: "游戏账号 <noreply@example.com>",
		SMTP: &accounts.SMTPConfig{Host: "127.0.0.1", Port: srv.port, TLS: "none"},
	}, dir, nil)
	if err != nil {
		t.Fatalf("newSMTPMailer(non-ASCII From): %v", err)
	}
	data := map[string]string{
		"code":    "abc.secret123",
		"expires": "2026-12-01T12:15:00Z",
		"ttl":     "15m",
		"issuer":  "https://accounts.example.com",
	}
	if err := m.Send(context.Background(), "ada@example.com", accounts.MailPasswordReset, data); err != nil {
		t.Fatalf("Send(non-ASCII From): %v", err)
	}
	got, ok := srv.last()
	if !ok {
		t.Fatal("mock SMTP server received no message")
	}
	wantFrom := "From: " + mime.QEncoding.Encode("utf-8", "游戏账号") + " <noreply@example.com>\r\n"
	if !strings.Contains(got.data, wantFrom) {
		t.Fatalf("From header not RFC 2047 encoded:\n%s\nwant substring:\n%s", got.data, wantFrom)
	}

	// Context cancellation aborts a stalled SMTP connection promptly rather than waiting for smtpSendTimeout.
	stallLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stallLn.Close() }()
	_, portStr, _ := net.SplitHostPort(stallLn.Addr().String())
	stallPort, _ := strconv.Atoi(portStr)
	stallAccepted := make(chan net.Conn, 1)
	go func() {
		defer close(stallAccepted)
		conn, err := stallLn.Accept()
		if err == nil {
			stallAccepted <- conn
		}
	}()
	stallMailer, err := newSMTPMailer(&accounts.MailConfig{
		From: "noreply@example.com",
		SMTP: &accounts.SMTPConfig{Host: "127.0.0.1", Port: stallPort, TLS: "none"},
	}, dir, nil)
	if err != nil {
		t.Fatalf("newSMTPMailer(stall): %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sendDone := make(chan struct{})
	var stallWG sync.WaitGroup
	stallWG.Add(1)
	go func() {
		defer stallWG.Done()
		conn, ok := <-stallAccepted
		if !ok {
			return
		}
		defer func() { _ = conn.Close() }()
		cancel()
		<-sendDone
	}()
	start := time.Now()
	err = stallMailer.Send(ctx, "ada@example.com", accounts.MailPasswordReset, data)
	_ = stallLn.Close()
	close(sendDone)
	stallWG.Wait()
	if err == nil {
		t.Fatal("Send succeeded against stalled SMTP server")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancelled Send took %v, want prompt abort", elapsed)
	}
}

func extractCodeFromBody(t *testing.T, raw string) string {
	t.Helper()
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if id, sec, ok := strings.Cut(line, "."); ok && len(id) == 32 && len(sec) == 43 {
			return line
		}
	}
	t.Fatalf("no code line found in email:\n%s", raw)
	return ""
}
