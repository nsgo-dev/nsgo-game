package crashreport_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/crashreport"
)

// A CrashReport encodes a plain error panic as its message, with the recent steps and metadata.
func ExampleCrashReport() {
	r := crashreport.CrashReport{
		Timestamp: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Panic:     errors.New("boom"),
		Message:   "boom",
		Step:      7,
		LastSteps: []crashreport.StepRecord{{Step: 7, DT: 16 * time.Millisecond, Summary: "physics"}},
		Metadata:  map[string]string{"version": "1.0.0"},
	}
	data, err := json.Marshal(r)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(data))
	// Output:
	// {"timestamp":"2026-01-02T03:04:05Z","panic":"boom","message":"boom","stack":"","step":7,"last_steps":[{"step":7,"dt":16000000,"summary":"physics"}],"metadata":{"version":"1.0.0"}}
}

// Fingerprint groups crashes by their application frames, so the same bug at shifted line numbers and addresses gets one key.
func ExampleCrashReport_Fingerprint() {
	stack := func(line int, arg string) string {
		return fmt.Sprintf("goroutine 1 [running]:\nmain.step(%s)\n\t/src/main.go:%d +0x20\nmain.main()\n\t/src/main.go:%d +0x10\n", arg, line, line+10)
	}
	a := crashreport.CrashReport{Message: "boom", Stack: stack(10, "0xc000012345")}
	b := crashreport.CrashReport{Message: "boom", Stack: stack(14, "0xc000099999")}
	c := crashreport.CrashReport{Message: "other", Stack: "goroutine 1 [running]:\nmain.load()\n\t/src/load.go:3 +0x8\n"}
	fmt.Println(strings.HasPrefix(a.Fingerprint(), "sha256:"))
	fmt.Println(a.Fingerprint() == b.Fingerprint())
	fmt.Println(a.Fingerprint() == c.Fingerprint())
	// Output:
	// true
	// true
	// false
}

// ScrubPII strips user home directories, emails, bearer tokens and forbidden PII metadata keys while keeping Fingerprint stable.
func ExampleScrubPII() {
	r := crashreport.CrashReport{
		Message: "failed for player@example.com with Bearer secret_token_12345",
		Stack:   "goroutine 1 [running]:\nmain.step(0x1)\n\t/" + "Users/you/game/main.go:10 +0x20\n",
		Metadata: map[string]string{
			"version": "1.0.0",
			"email":   "player@example.com",
		},
	}
	before := r.Fingerprint()
	crashreport.ScrubPII(&r)
	fmt.Println(r.Message)
	fmt.Println(r.Fingerprint() == before)
	fmt.Println(r.Metadata)
	// Output:
	// failed for <redacted-email> with Bearer <redacted-token>
	// true
	// map[version:1.0.0]
}
