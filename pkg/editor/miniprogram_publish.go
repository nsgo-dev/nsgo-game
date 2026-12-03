package editor

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/game/internal/releaseplan"
	"github.com/nsgo-dev/game/pkg/project"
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

const minMiniProgramUploadKeyLen = 16

// ValidateMiniProgramDescription checks a version description accepted by WeChat and Douyin.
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

func validateMiniProgramUploadKey(key string) error {
	if len(key) < minMiniProgramUploadKeyLen {
		return errors.New("editor: mini-program upload key is too short")
	}
	return nil
}

var miniProgramInvalidIPPattern = regexp.MustCompile(`(?i)invalid ip:?\s*([0-9a-f:.]+)`)

// ParseMiniProgramRefusedIP returns the address reported by a provider's invalid-IP refusal.
func ParseMiniProgramRefusedIP(text string) (netip.Addr, bool) {
	m := miniProgramInvalidIPPattern.FindStringSubmatch(text)
	if m == nil {
		return netip.Addr{}, false
	}
	raw := m[1]
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		addr, err = netip.ParseAddr(strings.TrimRight(raw, "."))
	}
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

var miniProgramKeyRejections = []string{"invalid signature", "signature error", "signature verification failed", "invalid private key", "invalid privatekey", "private key is invalid", "privatekey is invalid", "upload key rejected", "签名错误", "私钥错误", "密钥错误"}

// IsMiniProgramKeyRejection reports whether provider output rejects the upload key itself.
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
	miniProgramPEMPattern     = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?(?:-----END [A-Z0-9 ]+-----|\z)`)
	miniProgramKeyPathPattern = regexp.MustCompile(`(?i)[^\s"'()<>\[\]{},;=|]*\.(?:key|pem|p8)\b`)
)

func scrubMiniProgramText(text string, secrets []string) string {
	text = redactSecrets(text, miniProgramSecretFragments(secrets))
	text = miniProgramPEMPattern.ReplaceAllString(text, "<redacted-private-key>")
	return miniProgramKeyPathPattern.ReplaceAllString(text, "<redacted-key-path>")
}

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

// maxMiniPublishDescription is the longest description WeChat and Douyin take with an upload, in characters.
const maxMiniPublishDescription = 200

// validateMiniPublishDescription refuses a description WeChat or Douyin would not take: more than 200 characters, or a line break or other control character, which the vendor tools pass on one command line.
func validateMiniPublishDescription(desc string) error {
	if n := utf8.RuneCountInString(desc); n > maxMiniPublishDescription {
		return fmt.Errorf("editor: the upload description is %d characters; WeChat and Douyin take at most %d", n, maxMiniPublishDescription)
	}
	if strings.IndexFunc(desc, unicode.IsControl) >= 0 {
		return errors.New("editor: the upload description must be one line")
	}
	return nil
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

// ValidateMiniProgramPreflight validates app identity, a major.minor.patch version, the upload key when there is one, and optional source-IP restrictions before an upload reaches a provider. The upload itself first runs nsgo publish miniprogram -check, which asks WeChat whether the key's IP allowlist takes this machine.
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
	// Without a key nsgo publish miniprogram drives the logged-in WeChat DevTools, tmg or tma instead, so only a key that is there is checked.
	if p.UploadKey != "" && len([]byte(p.UploadKey)) < 16 {
		return errors.New("editor: mini-program upload key is too short")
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
