package voice_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/voice"
)

func FuzzDecodePacket(f *testing.F) {
	ima := voice.NewIMAADPCMCodec(16000, 320)
	pcm := make([]float32, 320)
	synthSpeechFrame(pcm, 16000, 0, 0.5)
	enc := make([]byte, 512)
	n, _ := ima.Encode(enc, pcm)

	valid, _ := voice.AppendPacket(nil, voice.Packet{
		Codec:     voice.CodecIMAADPCM,
		Channel:   voice.ChannelProximity3D,
		Speaker:   1,
		Sequence:  42,
		Timestamp: 1280,
		Payload:   enc[:n],
	})
	eot, _ := voice.AppendPacket(nil, voice.Packet{
		Codec:   voice.CodecIMAADPCM,
		Channel: voice.ChannelGlobal,
		Flags:   voice.FlagEndOfTalk,
		Speaker: 1,
	})

	f.Add(valid)
	f.Add(eot)
	f.Add([]byte{})
	f.Add([]byte{1, 1, 0, 0})
	f.Add(make([]byte, voice.PacketHeaderSize))

	reenc := make([]byte, voice.PacketHeaderSize+voice.MaxPacketPayloadBytes)
	f.Fuzz(func(t *testing.T, data []byte) {
		pkt, err := voice.DecodePacket(data)
		if err != nil {
			return
		}
		if pkt.Version != voice.PacketVersion {
			t.Fatalf("decoded invalid version %d", pkt.Version)
		}
		if !pkt.Channel.Valid() {
			t.Fatalf("decoded invalid channel %d", pkt.Channel)
		}
		if len(pkt.Payload) > voice.MaxPacketPayloadBytes {
			t.Fatalf("decoded oversized payload %d", len(pkt.Payload))
		}
		wn, err := voice.EncodePacket(reenc, pkt)
		if err != nil {
			t.Fatalf("re-encode failed for decoded packet: %v", err)
		}
		if wn != len(data) {
			t.Fatalf("re-encoded length %d != input length %d", wn, len(data))
		}
	})
}

func FuzzIMAADPCMDecode(f *testing.F) {
	ima := voice.NewIMAADPCMCodec(16000, 320)
	pcm := make([]float32, 320)
	synthSpeechFrame(pcm, 16000, 0, 0.6)
	enc := make([]byte, 512)
	n, _ := ima.Encode(enc, pcm)

	f.Add(enc[:n])
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 1, 0})
	f.Add([]byte{0xFF, 0x7F, 88, 0x40, 0x01})
	f.Add([]byte{0x00, 0x80, 99, 0x02, 0x00, 0xAB})

	dst := make([]float32, voice.MaxFrameSamples)
	f.Fuzz(func(t *testing.T, data []byte) {
		count, err := ima.Decode(dst, data)
		if err != nil {
			return
		}
		if count <= 0 || count > voice.MaxFrameSamples {
			t.Fatalf("invalid decoded count %d", count)
		}
		for i := range count {
			v := dst[i]
			if v != v || !(v >= -1.01) || !(v <= 1.01) {
				t.Fatalf("out-of-range decoded sample[%d] = %v", i, v)
			}
		}
	})
}
