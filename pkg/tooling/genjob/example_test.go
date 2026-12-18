package genjob_test

import (
	"bytes"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genjob"
)

const jobYAML = `version: 1
requestId: req_123
generator: pixel-gen
tool: generate
kind: images
target: art/slime.png
parameters:
  count: "2"
  prompt: a slime
fingerprint: 3f79bb7b435b05321651daefd374cdc681dc06faa65e374e38337b88ca046dea
state: completed
phase: downloaded
candidates:
  - file: candidate-01.png
    mediaType: image/png
    bytes: 10240
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
`

// ExampleParse reads a job record, writes it back unchanged and refuses an invalid state.
func ExampleParse() {
	job, err := genjob.Parse([]byte(jobYAML))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(job.RequestID, job.State, job.Target)
	fmt.Println("prompt:", job.Parameters["prompt"])
	fmt.Println("candidate:", job.Candidates[0].FileName, job.Candidates[0].Bytes)

	out, err := genjob.Encode(job)
	fmt.Println("round trip unchanged:", err == nil && bytes.Equal(out, []byte(jobYAML)))

	job.State = "paused"
	if e, ok := loaderr.As(genjob.Validate(job)); ok {
		fmt.Println(e.Field+":", e.Problem)
	}
	// Output:
	// req_123 completed art/slime.png
	// prompt: a slime
	// candidate: candidate-01.png 10240
	// round trip unchanged: true
	// state: genjob: invalid state "paused"
}
