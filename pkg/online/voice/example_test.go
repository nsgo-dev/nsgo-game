package voice_test

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/voice"
)

// One 20 ms speech frame is compressed with IMA-ADPCM, framed as a team-channel datagram, and decoded on the receiving side; Client and Server run these steps for every frame.
func ExampleNewIMAADPCMCodec() {
	codec := voice.NewIMAADPCMCodec(voice.DefaultSampleRate, voice.DefaultFrameSamples)
	pcm := make([]float32, codec.FrameSamples())
	for i := range pcm {
		pcm[i] = 0.5 * float32(math.Sin(2*math.Pi*440*float64(i)/float64(codec.SampleRate())))
	}

	payload := make([]byte, codec.MaxEncodedSize(len(pcm)))
	n, err := codec.Encode(payload, pcm)
	if err != nil {
		panic(err)
	}
	datagram, err := voice.AppendPacket(nil, voice.Packet{
		Codec:    codec.ID(),
		Channel:  voice.ChannelTeam,
		Speaker:  netplay.PeerID(7),
		Sequence: 1,
		GroupID:  2,
		Payload:  payload[:n],
	})
	if err != nil {
		panic(err)
	}
	fmt.Printf("samples=%d payload=%dB datagram=%dB\n", len(pcm), n, len(datagram))

	pkt, err := voice.DecodePacket(datagram)
	if err != nil {
		panic(err)
	}
	out := make([]float32, codec.FrameSamples())
	m, err := codec.Decode(out, pkt.Payload)
	if err != nil {
		panic(err)
	}
	var peak float32
	for _, s := range out[:m] {
		peak = max(peak, s)
	}
	fmt.Printf("speaker=%d channel=%s team=%d decoded=%d loud=%v\n", pkt.Speaker, pkt.Channel, pkt.GroupID, m, peak > 0.4)
	// Output:
	// samples=320 payload=165B datagram=185B
	// speaker=7 channel=team team=2 decoded=320 loud=true
}
