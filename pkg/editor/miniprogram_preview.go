package editor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/keychain"
	"github.com/nsgo-dev/nsgo/core"
)

// MiniProgramAction says what a request to a WeChat or Douyin mini program or mini game destination asks nsgo publish miniprogram, and through it the vendor's developer tool, to do.
type MiniProgramAction string

const (
	// MiniProgramUpload uploads a development version with a major.minor.patch version and a description. It is the zero value, so every request from Review uploads is an upload.
	MiniProgramUpload MiniProgramAction = ""
	// MiniProgramPreview previews the package: the tool writes a QR image to ReleaseUploadRequest.PreviewQRPath that only the app's administrators, developers and testers can scan.
	MiniProgramPreview MiniProgramAction = "preview"
	// MiniProgramCheck only checks that this machine may upload (-check): the tool, its login or the upload key, the AppID and, for WeChat with an upload key, its IP allowlist, whose refusal names the address the vendor saw.
	MiniProgramCheck MiniProgramAction = "check"
)

// MiniProgramTask names a person-started task on a mini program destination outside Review uploads.
type MiniProgramTask string

const (
	// MiniProgramTaskPreview previews the built package and keeps the QR image beside it.
	MiniProgramTaskPreview MiniProgramTask = "preview"
	// MiniProgramTaskIPCheck runs nsgo publish miniprogram -check on the built package to learn whether the vendor takes uploads from this machine, and which address it sees when it does not.
	MiniProgramTaskIPCheck MiniProgramTask = "ip_check"
)

// ErrMiniProgramPersonOnly is returned when an agent tries to start a mini program preview or IP check: both send the upload key to the vendor, so only the person starts them.
var ErrMiniProgramPersonOnly = errors.New("editor: only the person can start a mini-program preview or IP check")

// ErrMiniProgramTaskRunning is returned when a mini program preview or IP check is already running.
var ErrMiniProgramTaskRunning = errors.New("editor: a mini-program preview or IP check is already running")

// miniProgramToolTimeout bounds one run of a vendor's developer tool, which can hang on a network that drops its connection.
const miniProgramToolTimeout = 180 * time.Second

// maxMiniProgramQRBytes bounds the QR image read back from the developer tool.
const maxMiniProgramQRBytes = 4 << 20

// MiniProgramStatus is the Build and Release screen's state of one WeChat or Douyin destination: its latest phone preview, IP check and upload key status. It never holds the key or a path to it.
type MiniProgramStatus struct {
	Destination PublishDestination `json:"destination"`
	// Task is the running task, or the last one that ran.
	Task    MiniProgramTask `json:"task,omitempty"`
	Running bool            `json:"running,omitempty"`
	// QRImagePath is the latest preview's QR image, project-relative with forward slashes when it is inside the project.
	QRImagePath string `json:"qrImagePath,omitempty"`
	// QRVersion changes with every new QR image.
	QRVersion uint64 `json:"qrVersion,omitempty"`
	// QRExpiresAt is when the QR image stops working, when the tool reported it.
	QRExpiresAt time.Time `json:"qrExpiresAt,omitzero"`
	// ReportedIP is the address the vendor refused in its "invalid ip" error: the one to add to the upload IP allowlist.
	ReportedIP string `json:"reportedIp,omitempty"`
	// IPAllowed is set when the last IP check went through, so the current address is on the allowlist.
	IPAllowed bool `json:"ipAllowed,omitempty"`
	// KeyRejected is set when the vendor refused the saved upload key; saving a newer key clears it.
	KeyRejected bool   `json:"keyRejected,omitempty"`
	Err         string `json:"err,omitempty"`
}

type miniProgramDestState struct {
	task        MiniProgramTask
	running     bool
	qrPath      string
	qrRelPath   string
	qrPixels    *image.RGBA
	qrVersion   uint64
	qrExpiresAt time.Time
	reportedIP  string
	ipAllowed   bool
	keyRejected bool
	// keyGen counts the keys saved or deleted for dest, so a refusal of a key read before a newer one was saved does not mark the newer one.
	keyGen uint64
	err    string
}

type miniProgramState struct {
	dests       map[PublishDestination]*miniProgramDestState
	run         *releaseUploadRun
	lastErr     error
	nextVersion uint64
}

// destLocked returns dest's state, creating it. Hold e.buildRelease.mu.
func (s *miniProgramState) destLocked(dest PublishDestination) *miniProgramDestState {
	if s.dests == nil {
		s.dests = make(map[PublishDestination]*miniProgramDestState)
	}
	d := s.dests[dest]
	if d == nil {
		d = &miniProgramDestState{}
		s.dests[dest] = d
	}
	return d
}

func (d *miniProgramDestState) snapshot(dest PublishDestination) MiniProgramStatus {
	return MiniProgramStatus{
		Destination: dest,
		Task:        d.task,
		Running:     d.running,
		QRImagePath: d.qrRelPath,
		QRVersion:   d.qrVersion,
		QRExpiresAt: d.qrExpiresAt,
		ReportedIP:  d.reportedIP,
		IPAllowed:   d.ipAllowed,
		KeyRejected: d.keyRejected,
		Err:         d.err,
	}
}

// miniProgramStatusesLocked returns the state of every mini program destination that has any, in AllPublishDestinations order. Hold e.buildRelease.mu.
func (e *Editor) miniProgramStatusesLocked() []MiniProgramStatus {
	var out []MiniProgramStatus
	for _, dest := range AllPublishDestinations() {
		if d := e.buildRelease.miniPrograms.dests[dest]; d != nil {
			out = append(out, d.snapshot(dest))
		}
	}
	return out
}

// MiniProgramStatus returns the preview, IP check and key status of a WeChat or Douyin destination.
func (e *Editor) MiniProgramStatus(dest PublishDestination) MiniProgramStatus {
	if e == nil {
		return MiniProgramStatus{Destination: dest}
	}
	e.buildRelease.mu.Lock()
	defer e.buildRelease.mu.Unlock()
	if d := e.buildRelease.miniPrograms.dests[dest]; d != nil {
		return d.snapshot(dest)
	}
	return MiniProgramStatus{Destination: dest}
}

// MiniProgramPreviewImage returns the pixels of dest's latest preview QR image and its version, or nil when there is none.
func (e *Editor) MiniProgramPreviewImage(dest PublishDestination) (*image.RGBA, uint64) {
	if e == nil {
		return nil, 0
	}
	e.buildRelease.mu.Lock()
	defer e.buildRelease.mu.Unlock()
	if d := e.buildRelease.miniPrograms.dests[dest]; d != nil {
		return d.qrPixels, d.qrVersion
	}
	return nil, 0
}

// MiniProgramKeyRejected reports whether the vendor refused dest's saved upload key. The mark clears when a newer key is saved.
func (e *Editor) MiniProgramKeyRejected(dest PublishDestination) bool {
	return e.MiniProgramStatus(dest).KeyRejected
}

// clearMiniProgramKeyRejected drops dest's key-rejected mark after a run that the vendor accepted.
func (e *Editor) clearMiniProgramKeyRejected(dest PublishDestination) {
	e.buildRelease.mu.Lock()
	if d := e.buildRelease.miniPrograms.dests[dest]; d != nil && d.keyRejected {
		d.keyRejected = false
		e.buildRelease.rev++
	}
	e.buildRelease.mu.Unlock()
}

// replaceMiniProgramKey records that dest's key was saved or deleted: it drops the key-rejected mark and makes refusals of the key a running task or upload read earlier leave the mark alone.
func (e *Editor) replaceMiniProgramKey(dest PublishDestination) {
	if _, mini := miniProgramProvider(dest); !mini {
		return
	}
	e.buildRelease.mu.Lock()
	d := e.buildRelease.miniPrograms.destLocked(dest)
	d.keyGen++
	if d.keyRejected {
		d.keyRejected = false
		e.buildRelease.rev++
	}
	e.buildRelease.mu.Unlock()
}

// miniProgramKeyGen returns dest's key generation. Read it before reading the key from the keychain, so a key saved in between is never marked by the refusal of the one read.
func (e *Editor) miniProgramKeyGen(dest PublishDestination) uint64 {
	e.buildRelease.mu.Lock()
	defer e.buildRelease.mu.Unlock()
	if d := e.buildRelease.miniPrograms.dests[dest]; d != nil {
		return d.keyGen
	}
	return 0
}

// SetReleaseUploadDescription sets the version description a WeChat or Douyin row of Review uploads uploads with, at most MaxMiniProgramDescriptionLen characters on one line.
func (e *Editor) SetReleaseUploadDescription(platform, description string) error {
	if e == nil {
		return ErrNoProject
	}
	description = strings.TrimSpace(description)
	if err := ValidateMiniProgramDescription(description); err != nil {
		return err
	}
	e.buildRelease.mu.Lock()
	defer e.buildRelease.mu.Unlock()
	rev := &e.buildRelease.uploadReview
	if !rev.open {
		return ErrUploadRequiresConfirmation
	}
	if rev.run != nil {
		return ErrReleaseUploadRunning
	}
	for i := range rev.items {
		if rev.items[i].Platform != platform {
			continue
		}
		if _, mini := miniProgramProvider(rev.items[i].Destination); !mini {
			return fmt.Errorf("editor: %s takes no version description", rev.items[i].DestinationLabel)
		}
		// The Review uploads row's text field owns what is typed, so the rev is not bumped and the row is not rebuilt under the caret.
		rev.items[i].Description = description
		return nil
	}
	return fmt.Errorf("editor: no upload row for %q", platform)
}

// PreviewMiniProgram previews dest's built package with the vendor's developer tool. The tool returns a QR image that only the app's administrators, developers and testers can scan on a phone; it is kept beside the package as <target>-preview.png in the build output directory and shown on the Build and Release screen (MiniProgramStatus, MiniProgramPreviewImage). Only the person can start it, never an agent. It runs in the background; WaitMiniProgramTask waits for it.
func (e *Editor) PreviewMiniProgram(dest PublishDestination) error {
	return e.startMiniProgramTask(dest, MiniProgramTaskPreview)
}

// CheckMiniProgramUploadIP runs nsgo publish miniprogram -check with dest's upload key on the built package, which previews a throwaway project to learn the address the vendor sees and names it in its "invalid ip" refusal (MiniProgramStatus.ReportedIP) when the address is missing from the upload IP allowlist. A public-IP lookup would report a proxy's address instead. Only the person can start it, never an agent.
func (e *Editor) CheckMiniProgramUploadIP(dest PublishDestination) error {
	return e.startMiniProgramTask(dest, MiniProgramTaskIPCheck)
}

// MiniProgramTaskRunning reports whether a mini program preview or IP check is running.
func (e *Editor) MiniProgramTaskRunning() bool {
	if e == nil {
		return false
	}
	e.buildRelease.mu.Lock()
	defer e.buildRelease.mu.Unlock()
	return e.buildRelease.miniPrograms.run != nil
}

// CancelMiniProgramTask cancels a running mini program preview or IP check.
func (e *Editor) CancelMiniProgramTask() {
	if e == nil {
		return
	}
	e.buildRelease.mu.Lock()
	run := e.buildRelease.miniPrograms.run
	e.buildRelease.mu.Unlock()
	if run != nil {
		run.cancel()
	}
}

// WaitMiniProgramTask blocks until a running mini program preview or IP check finishes and returns its error. An IP check that learns the refused address is not an error.
func (e *Editor) WaitMiniProgramTask() error {
	if e == nil {
		return nil
	}
	e.buildRelease.mu.Lock()
	run := e.buildRelease.miniPrograms.run
	e.buildRelease.mu.Unlock()
	if run != nil {
		<-run.done
	}
	if e.flushBuildReleaseStatus() {
		e.notify()
	}
	e.buildRelease.mu.Lock()
	defer e.buildRelease.mu.Unlock()
	return e.buildRelease.miniPrograms.lastErr
}

type miniProgramTaskJob struct {
	dest       PublishDestination
	task       MiniProgramTask
	target     string
	kcAccount  string
	req        ReleaseUploadRequest
	qrPath     string
	qrRelPath  string
	scratchDir string
}

func (e *Editor) startMiniProgramTask(dest PublishDestination, task MiniProgramTask) error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	if e.AgentActorActive() || e.AgentMutating() {
		return ErrMiniProgramPersonOnly
	}
	if e.playing {
		return ErrPlaying
	}
	provider, ok := miniProgramProvider(dest)
	if !ok {
		return fmt.Errorf("editor: %s is not a mini-program destination", dest.DisplayName())
	}
	appID := e.miniProgramAppID(dest)
	if err := ValidateMiniProgramAppID(provider, appID); err != nil {
		return err
	}
	// A preview without a key drives the vendor tool logged in on this machine; the IP allowlist belongs to the key, so checking it needs one.
	if task == MiniProgramTaskIPCheck && !e.HasPublishCredential(dest) {
		return fmt.Errorf("editor: save the %s upload key in the system keychain first", dest.DisplayName())
	}
	projectDir := filepath.Dir(e.ProjectPath)
	target, _ := miniPublishTarget(dest)
	action := MiniProgramPreview
	if task == MiniProgramTaskIPCheck {
		action = MiniProgramCheck
	}
	job := miniProgramTaskJob{
		dest:      dest,
		task:      task,
		target:    target,
		kcAccount: e.publishKeychainAccount(dest),
		req: ReleaseUploadRequest{
			ProjectDir:        projectDir,
			Platform:          releaseplan.PlatformOf(target),
			Targets:           []string{target},
			Destination:       dest,
			DestinationLabel:  dest.DisplayName(),
			MiniProgramAction: action,
			AppID:             appID,
		},
	}
	switch task {
	case MiniProgramTaskPreview, MiniProgramTaskIPCheck:
		item, ok := e.miniProgramUploadItem(dest, target)
		if !ok {
			return fmt.Errorf("editor: no export preset builds %s", target)
		}
		artifact, err := resolveBuildReleasePath(projectDir, item.ArtifactPath, false)
		if err != nil {
			return err
		}
		if _, err := os.Stat(artifact); err != nil {
			return fmt.Errorf("editor: build %s before previewing or checking it (%s not found)", target, item.ArtifactName)
		}
		outDir := filepath.Join(projectDir, releaseplan.DefaultOutput)
		if nsgoCfg, err := releaseplan.ReadNSGoSettings(projectDir); err == nil {
			if resolved, err := releaseplan.OutputDir(projectDir, releaseplan.Options{}, releaseplan.SettingsFromProject(e.Project), nsgoCfg); err == nil {
				outDir = resolved
			}
		}
		job.req.OutputDir = outDir
		job.req.Version = item.Version
		job.req.ArtifactPath = artifact
		job.req.ArtifactName = item.ArtifactName
		job.req.SizeBytes = item.SizeBytes
		job.req.Description = item.Description
		if task == MiniProgramTaskIPCheck {
			break
		}
		job.qrPath = filepath.Join(outDir, target+"-preview.png")
		job.qrRelPath = job.qrPath
		if rel, err := filepath.Rel(projectDir, job.qrPath); err == nil && !strings.HasPrefix(rel, "..") {
			job.qrRelPath = filepath.ToSlash(rel)
		}
	default:
		return fmt.Errorf("editor: unknown mini-program task %q", task)
	}

	e.buildRelease.mu.Lock()
	state := &e.buildRelease.miniPrograms
	if state.run != nil {
		e.buildRelease.mu.Unlock()
		return ErrMiniProgramTaskRunning
	}
	if e.buildRelease.uploadReview.run != nil {
		e.buildRelease.mu.Unlock()
		return ErrReleaseUploadRunning
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &releaseUploadRun{cancel: cancel, done: make(chan struct{})}
	state.run = run
	state.lastErr = nil
	d := state.destLocked(dest)
	d.task = task
	d.running = true
	d.err = ""
	if task == MiniProgramTaskIPCheck {
		d.reportedIP = ""
		d.ipAllowed = false
	}
	e.buildRelease.rev++
	e.buildRelease.mu.Unlock()

	uploader := e.ReleaseUploader
	if uploader == nil {
		uploader = loggingReleaseUploader{inner: defaultReleaseUploader{}, log: e.childLogWriter(ChildLogReleaseBuild)}
	}
	if task == MiniProgramTaskPreview {
		e.Status = fmt.Sprintf("Previewing on %s…", dest.DisplayName())
	} else {
		e.Status = fmt.Sprintf("Checking the %s upload IP…", dest.DisplayName())
	}
	e.notify()
	go e.runMiniProgramTask(ctx, e.scope, run, job, e.activeKeychain(), uploader)
	return nil
}

// miniProgramUploadItem returns the Review uploads row that publishes target: the open dialog's row for dest when there is one, else the row of the first preset that builds target.
func (e *Editor) miniProgramUploadItem(dest PublishDestination, target string) (ReleaseUploadItem, bool) {
	e.buildRelease.mu.Lock()
	var open []ReleaseUploadItem
	if e.buildRelease.uploadReview.open {
		open = slices.Clone(e.buildRelease.uploadReview.items)
	}
	e.buildRelease.mu.Unlock()
	for _, it := range open {
		if it.Destination == dest {
			return it, true
		}
	}
	for _, it := range e.buildReviewUploadItems() {
		if it.Destination == dest || slices.Contains(it.Targets, target) {
			return it, true
		}
	}
	return ReleaseUploadItem{}, false
}

func (e *Editor) runMiniProgramTask(ctx context.Context, scope *core.Scope, run *releaseUploadRun, job miniProgramTaskJob, kc keychain.Store, uploader ReleaseUploader) {
	defer run.finish()
	defer run.cancel()

	var (
		taskErr  error
		pixels   *image.RGBA
		expires  time.Time
		ipResult string
		allowed  bool
		rejected bool
	)
	keyGen := e.miniProgramKeyGen(job.dest)
	secret, kerr := kc.Get(PublishKeychainService, job.kcAccount)
	switch {
	case kerr != nil && errors.Is(kerr, keychain.ErrNotFound) && job.task == MiniProgramTaskPreview:
		// nsgo publish miniprogram previews with the vendor tool logged in on this machine.
		secret = ""
	case kerr != nil && errors.Is(kerr, keychain.ErrNotFound):
		taskErr = fmt.Errorf("editor: missing %s credential in system keychain", job.dest.DisplayName())
	case kerr != nil:
		taskErr = kerr
	default:
		taskErr = validateMiniProgramUploadKey(secret)
	}
	if taskErr == nil {
		job.req.Credential = PublishCredential{Destination: job.dest, Secret: secret}
		pixels, expires, taskErr = e.runMiniProgramTool(ctx, &job, uploader)
		if taskErr != nil && ctx.Err() == nil {
			msg := scrubMiniProgramText(taskErr.Error(), []string{secret})
			taskErr = errors.New(msg)
			if addr, ok := ParseMiniProgramRefusedIP(msg); ok {
				ipResult = addr.String()
			}
			rejected = IsMiniProgramKeyRejection(msg)
			if job.task == MiniProgramTaskIPCheck && ipResult != "" {
				// The refusal is what the check is for: it names the address to allowlist.
				taskErr = nil
			}
		} else if taskErr == nil && job.task == MiniProgramTaskIPCheck {
			allowed = true
		}
	}

	e.buildRelease.mu.Lock()
	state := &e.buildRelease.miniPrograms
	if state.run == run {
		state.run = nil
		d := state.destLocked(job.dest)
		d.running = false
		d.reportedIP = ipResult
		d.ipAllowed = allowed
		if rejected && d.keyGen == keyGen {
			d.keyRejected = true
		}
		switch {
		case ctx.Err() != nil:
			taskErr = ctx.Err()
			d.err = ""
			e.buildRelease.pendingStatus = "Mini program task cancelled"
		case taskErr != nil:
			d.err = taskErr.Error()
			e.buildRelease.pendingStatus = d.err
		case job.task == MiniProgramTaskPreview:
			state.nextVersion++
			d.qrPath = job.qrPath
			d.qrRelPath = job.qrRelPath
			d.qrPixels = pixels
			d.qrVersion = state.nextVersion
			d.qrExpiresAt = expires
			d.keyRejected = false
			e.buildRelease.pendingStatus = fmt.Sprintf("Scan the %s preview QR code on a phone", job.dest.DisplayName())
		case allowed:
			d.keyRejected = false
			e.buildRelease.pendingStatus = fmt.Sprintf("%s accepts uploads from this address", job.dest.DisplayName())
		default:
			e.buildRelease.pendingStatus = fmt.Sprintf("Add %s to the %s upload IP allowlist", ipResult, job.dest.DisplayName())
		}
		state.lastErr = taskErr
		e.buildRelease.hasPendingStatus = true
		e.buildRelease.rev++
	}
	e.buildRelease.mu.Unlock()
	if scope != nil {
		scope.Post(func() {
			e.flushBuildReleaseStatus()
			e.notify()
		})
	}
}

// runMiniProgramTool runs the uploader's preview or check for job, bounded by miniProgramToolTimeout. A preview's QR image is written to a temporary name beside its final one, decoded, and renamed into place only when it is a PNG.
func (e *Editor) runMiniProgramTool(ctx context.Context, job *miniProgramTaskJob, uploader ReleaseUploader) (*image.RGBA, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, miniProgramToolTimeout)
	defer cancel()

	var finalQR string
	if job.task == MiniProgramTaskPreview {
		if err := os.MkdirAll(filepath.Dir(job.qrPath), 0o755); err != nil {
			return nil, time.Time{}, err
		}
		f, err := os.CreateTemp(filepath.Dir(job.qrPath), "."+job.target+"-preview-*.png")
		if err != nil {
			return nil, time.Time{}, err
		}
		tmp := f.Name()
		_ = f.Close()
		_ = os.Remove(tmp)
		defer func() { _ = os.Remove(tmp) }()
		job.req.PreviewQRPath = tmp
		finalQR = job.qrPath
	}

	res, err := uploader.Upload(ctx, job.req, nil)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, time.Time{}, fmt.Errorf("editor: %s developer tool did not finish within %s", job.dest.DisplayName(), miniProgramToolTimeout)
		}
		return nil, time.Time{}, err
	}
	if finalQR == "" {
		return nil, time.Time{}, nil
	}
	pixels, err := readMiniProgramQR(job.req.PreviewQRPath)
	if err != nil {
		return nil, time.Time{}, err
	}
	if err := os.Rename(job.req.PreviewQRPath, finalQR); err != nil {
		return nil, time.Time{}, err
	}
	return pixels, res.QRExpiresAt, nil
}

// readMiniProgramQR reads and decodes the PNG QR image the developer tool wrote.
func readMiniProgramQR(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("editor: the developer tool wrote no preview QR image: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxMiniProgramQRBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxMiniProgramQRBytes {
		return nil, errors.New("editor: the preview QR image is larger than 4 MiB")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("editor: the preview QR image is not a PNG: %w", err)
	}
	return imageToRGBA(img), nil
}

// noteMiniProgramUploadFailure records what msg, the scrubbed error of a failed Review uploads upload to dest with the key of generation keyGen, says about the address and the key.
func (e *Editor) noteMiniProgramUploadFailure(dest PublishDestination, keyGen uint64, msg string) {
	addr, refused := ParseMiniProgramRefusedIP(msg)
	rejected := IsMiniProgramKeyRejection(msg)
	if !refused && !rejected {
		return
	}
	e.buildRelease.mu.Lock()
	d := e.buildRelease.miniPrograms.destLocked(dest)
	if refused {
		d.reportedIP = addr.String()
		d.ipAllowed = false
	}
	if rejected && d.keyGen == keyGen {
		d.keyRejected = true
	}
	e.buildRelease.rev++
	e.buildRelease.mu.Unlock()
}
