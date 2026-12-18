package editor

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// MiniProgramPreflight contains the non-secret inputs checked before a
// developer-tool upload starts. The upload key itself is never returned in a
// readiness item or error.
type MiniProgramPreflight struct {
	Provider    string
	AppID       string
	Version     string
	Description string
	UploadKey   string
	RemoteIP    string
	IPAllowlist []string
}

// MaxMiniProgramDescriptionLen is the most characters a WeChat or Douyin version description may have.
const MaxMiniProgramDescriptionLen = 200

// minMiniProgramUploadKeyLen is the shortest upload key the preflight accepts, in bytes.
const minMiniProgramUploadKeyLen = 16

// maxMiniProgramAppIDLen bounds an AppID; WeChat's (wx…) and Douyin's (tt…) are 18 characters.
const maxMiniProgramAppIDLen = 32

// miniProgramProvider returns the platform name dest publishes to (the name after miniprogram_ or minigame_ in its NSGo target and its key under nsgo.yaml's miniprogram.appid or minigame.appid), or false when dest is not a mini program or mini game destination.
func miniProgramProvider(dest PublishDestination) (string, bool) {
	switch dest {
	case PublishDestWeChat, PublishDestWeChatGame:
		return "wechat", true
	case PublishDestDouyin, PublishDestDouyinGame:
		return "douyin", true
	default:
		return "", false
	}
}

// isMiniPublishDestination reports whether dest uploads through nsgo publish miniprogram: a WeChat or Douyin mini program or mini game.
func isMiniPublishDestination(dest PublishDestination) bool {
	_, ok := miniProgramProvider(dest)
	return ok
}

// isMiniGameDestination reports whether dest is a WeChat or Douyin mini game.
func isMiniGameDestination(dest PublishDestination) bool {
	return dest == PublishDestWeChatGame || dest == PublishDestDouyinGame
}

// miniPublishTarget returns the NSGo target nsgo publish miniprogram -target takes for dest (minigame_wechat, minigame_douyin, miniprogram_wechat or miniprogram_douyin), or false when dest is not a mini program or mini game destination.
func miniPublishTarget(dest PublishDestination) (string, bool) {
	provider, ok := miniProgramProvider(dest)
	if !ok {
		return "", false
	}
	if isMiniGameDestination(dest) {
		return "minigame_" + provider, true
	}
	return "miniprogram_" + provider, true
}

// miniAppIDFor returns the AppID cfg, an nsgo.yaml's settings, gives dest: minigame.appid.<platform> for a mini game, falling back to miniprogram.appid.<platform> as nsgo build does, and miniprogram.appid.<platform> for a mini program; "" for other destinations or when none is set.
func miniAppIDFor(cfg releaseplan.NSGoSettings, dest PublishDestination) string {
	provider, ok := miniProgramProvider(dest)
	if !ok {
		return ""
	}
	if isMiniGameDestination(dest) {
		if id := cfg.MiniGameAppID[provider]; id != "" {
			return id
		}
	}
	return cfg.MiniProgramAppID[provider]
}

// ValidateMiniProgramAppID checks that appID looks like an AppID the provider ("wechat" or "douyin") issues: its prefix (wx or tt) followed by ASCII letters and digits only. The error names nsgo.yaml's miniprogram.appid key, where the AppID is kept.
func ValidateMiniProgramAppID(provider, appID string) error {
	var prefix string
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "wechat":
		provider, prefix = "wechat", "wx"
	case "douyin":
		provider, prefix = "douyin", "tt"
	default:
		return fmt.Errorf("editor: unsupported mini-program provider %q", provider)
	}
	if appID == "" {
		return fmt.Errorf("editor: mini-program app id is required: set miniprogram.appid.%s in nsgo.yaml", provider)
	}
	ok := strings.HasPrefix(appID, prefix) && len(appID) > len(prefix) && len(appID) <= maxMiniProgramAppIDLen
	for i := 0; ok && i < len(appID); i++ {
		c := appID[i]
		ok = c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	if !ok {
		return fmt.Errorf("editor: %q is not a %s mini-program app id (%s followed by letters and digits)", appID, provider, prefix)
	}
	return nil
}

// ValidateMiniProgramDescription checks a version description: at most MaxMiniProgramDescriptionLen characters on one line, with no control characters.
func ValidateMiniProgramDescription(description string) error {
	if !utf8.ValidString(description) {
		return errors.New("editor: mini-program description is not valid UTF-8")
	}
	if n := utf8.RuneCountInString(description); n > MaxMiniProgramDescriptionLen {
		return fmt.Errorf("editor: mini-program description has %d characters, more than the %d WeChat and Douyin accept", n, MaxMiniProgramDescriptionLen)
	}
	for _, r := range description {
		if unicode.IsControl(r) {
			return errors.New("editor: mini-program description must be one line without control characters")
		}
	}
	return nil
}

// ValidateMiniProgramPreflight validates app identity, a major.minor.patch version, a description of at most MaxMiniProgramDescriptionLen characters, the upload key when there is one, and optional source-IP restrictions before an upload reaches a provider. Without a key, nsgo publish miniprogram drives the vendor tool logged in on this machine (WeChat DevTools, tmg or tma).
func ValidateMiniProgramPreflight(p MiniProgramPreflight) error {
	provider := strings.ToLower(strings.TrimSpace(p.Provider))
	if provider != "wechat" && provider != "douyin" {
		return fmt.Errorf("editor: unsupported mini-program provider %q", p.Provider)
	}
	if err := ValidateMiniProgramAppID(provider, p.AppID); err != nil {
		return err
	}
	version := strings.TrimSpace(p.Version)
	if version == "" {
		return errors.New("editor: mini-program version is required")
	}
	if !isMajorMinorPatch(version) {
		return fmt.Errorf("editor: mini-program version %q is not major.minor.patch (such as 1.2.3)", version)
	}
	if err := ValidateMiniProgramDescription(p.Description); err != nil {
		return err
	}
	if p.UploadKey != "" {
		if err := validateMiniProgramUploadKey(p.UploadKey); err != nil {
			return err
		}
	}
	if strings.TrimSpace(p.RemoteIP) == "" || len(p.IPAllowlist) == 0 {
		return nil
	}
	remote, err := netip.ParseAddr(strings.TrimSpace(p.RemoteIP))
	if err != nil {
		return fmt.Errorf("editor: invalid mini-program source IP: %w", err)
	}
	for _, raw := range p.IPAllowlist {
		prefix, parseErr := netip.ParsePrefix(strings.TrimSpace(raw))
		if parseErr == nil && prefix.Contains(remote) {
			return nil
		}
	}
	return errors.New("editor: mini-program source IP is outside the configured allowlist")
}

func validateMiniProgramUploadKey(key string) error {
	if len(key) < minMiniProgramUploadKeyLen {
		return errors.New("editor: mini-program upload key is too short")
	}
	return nil
}

// miniProgramInvalidIPPattern finds the address in WeChat's allowlist refusal, such as "invalid ip: 203.0.113.7, reference: …" (error code -10008), or in nsgo publish miniprogram's own wording of it, "WeChat refuses this upload key from 203.0.113.7: …".
var miniProgramInvalidIPPattern = &lazyRegexp{pattern: `(?i)(?:invalid ip:?|refuses this upload key from)\s*([0-9a-f:.]+)`}

// ParseMiniProgramRefusedIP returns the address in a developer tool's "invalid ip: X" refusal, the address the vendor saw the upload come from and the one to add to the upload IP allowlist, or false when text holds no such refusal.
func ParseMiniProgramRefusedIP(text string) (netip.Addr, bool) {
	m := miniProgramInvalidIPPattern.FindStringSubmatch(text)
	if m == nil {
		return netip.Addr{}, false
	}
	raw := m[1]
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		// A refusal that ends a sentence carries a trailing period, and nsgo publish's wording a colon.
		addr, err = netip.ParseAddr(strings.TrimRight(raw, ".:"))
	}
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// miniProgramKeyRejections are lower-case fragments of the developer tools' refusals of an upload key itself, as opposed to the address it is used from.
var miniProgramKeyRejections = []string{
	"invalid signature",
	"signature error",
	"signature verification failed",
	"invalid private key",
	"invalid privatekey",
	"private key is invalid",
	"privatekey is invalid",
	"upload key rejected",
	"签名错误",
	"私钥错误",
	"密钥错误",
}

// IsMiniProgramKeyRejection reports whether a developer tool's error text says the upload key itself was refused, rather than the address or the package.
func IsMiniProgramKeyRejection(text string) bool {
	lower := strings.ToLower(text)
	for _, frag := range miniProgramKeyRejections {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

var (
	// miniProgramPEMPattern matches a PEM block, or the start of one cut off by the end of the text.
	miniProgramPEMPattern = &lazyRegexp{pattern: `(?s)-----BEGIN [A-Z0-9 ]+-----.*?(?:-----END [A-Z0-9 ]+-----|\z)`}
	// miniProgramKeyPathPattern matches a path to a key file, such as WeChat's private.<appid>.key.
	miniProgramKeyPathPattern = &lazyRegexp{pattern: `(?i)[^\s"'()<>\[\]{},;=|]*\.(?:key|pem|p8)\b`}
)

// scrubMiniProgramText removes from a developer tool's output or error every copy of the upload key and every line of it, PEM blocks, and paths to key files, so none reaches a snapshot, a log line or an error.
func scrubMiniProgramText(text string, secrets []string) string {
	text = redactSecrets(text, miniProgramSecretFragments(secrets))
	text = miniProgramPEMPattern.ReplaceAllString(text, "<redacted-private-key>")
	return miniProgramKeyPathPattern.ReplaceAllString(text, "<redacted-key-path>")
}

// miniProgramSecretFragments returns secrets with each of their lines long enough to identify the key, since a tool prints a PEM key one line at a time.
func miniProgramSecretFragments(secrets []string) []string {
	out := slices.Clone(secrets)
	for _, s := range secrets {
		for line := range strings.Lines(s) {
			if line = strings.TrimSpace(line); len(line) >= minMiniProgramUploadKeyLen && !strings.HasPrefix(line, "-----") {
				out = append(out, line)
			}
		}
	}
	return out
}

// isMajorMinorPatch reports whether version is three dot-separated runs of ASCII digits, such as 1.2.3, the form WeChat and Douyin accept for an uploaded version.
func isMajorMinorPatch(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return false
			}
		}
	}
	return true
}

// miniProgramAppID returns the AppID nsgo.yaml beside the open project sets for dest (miniAppIDFor), or "" when dest is not a mini program or mini game destination or none is set.
func (e *Editor) miniProgramAppID(dest PublishDestination) string {
	if !isMiniPublishDestination(dest) || e == nil || e.ProjectPath == "" {
		return ""
	}
	cfg, err := releaseplan.ReadNSGoSettings(filepath.Dir(e.ProjectPath))
	if err != nil {
		return ""
	}
	return miniAppIDFor(cfg, dest)
}

// SetMiniProgramAppID validates appID and saves it as the AppID of dest in nsgo.yaml beside the open project, the AppID NSGo builds with, keeping every other key and comment: miniprogram.appid for PublishDestWeChat or PublishDestDouyin, minigame.appid for PublishDestWeChatGame or PublishDestDouyinGame, as a mini game's AppID is not its developer's mini program's. The AppID is not a secret, so it lives in the project; the upload key stays in the system keychain.
func (e *Editor) SetMiniProgramAppID(dest PublishDestination, appID string) error {
	if e == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	provider, ok := miniProgramProvider(dest)
	if !ok {
		return fmt.Errorf("editor: %s is not a mini-program destination", dest.DisplayName())
	}
	appID = strings.TrimSpace(appID)
	if err := ValidateMiniProgramAppID(provider, appID); err != nil {
		return err
	}
	target, err := resolveBuildReleasePath(filepath.Dir(e.ProjectPath), project.NSGoFileName, true)
	if err != nil {
		return err
	}
	existing, err := os.ReadFile(target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	set := project.SetNSGoMiniProgramAppID
	if isMiniGameDestination(dest) {
		set = project.SetNSGoMiniGameAppID
	}
	updated, err := set(existing, provider, appID)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(target, updated); err != nil {
		return err
	}
	e.filesRev++
	e.buildRelease.mu.Lock()
	for i := range e.buildRelease.uploadReview.items {
		if e.buildRelease.uploadReview.items[i].Destination == dest {
			e.buildRelease.uploadReview.items[i].AppID = appID
		}
	}
	e.buildRelease.rev++
	e.buildRelease.mu.Unlock()
	return nil
}
