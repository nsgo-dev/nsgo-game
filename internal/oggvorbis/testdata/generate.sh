#!/bin/sh
# Regenerates the Vorbis test vectors in this directory: each <name>.ogg is a synthetic signal encoded by libvorbis (through SoX) or by FFmpeg's own Vorbis encoder, and <name>.pcm is libvorbis's decode of it (through SoX) as raw signed 16-bit little-endian interleaved samples.
#
# Run it from this directory with sox (built with libvorbis) and ffmpeg on PATH. The signal is a tone, a gap of silence and a noise burst, so the encoder switches between short and long blocks.
set -eu

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# signal <rate> <channels> <out.wav>
signal() {
	rate=$1 ch=$2 out=$3
	sox -D -n -r "$rate" -c "$ch" -b 16 "$work/a.wav" synth 0.15 sine 220-3520 sine 330-1760 sine 440 sine 550 sine 660 sine 770 sine 880 sine 990 vol 0.5
	sox -D -n -r "$rate" -c "$ch" -b 16 "$work/b.wav" trim 0 0.05
	sox -D -n -r "$rate" -c "$ch" -b 16 "$work/c.wav" synth 0.02 whitenoise vol 0.7
	sox -D -n -r "$rate" -c "$ch" -b 16 "$work/d.wav" synth 0.13 square 110 sawtooth 165 triangle 220 square 275 sine 330 sine 385 sine 440 sine 495 vol 0.3
	sox -D "$work/a.wav" "$work/b.wav" "$work/c.wav" "$work/d.wav" "$out"
}

# libvorbis <name> <rate> <channels> <quality>
libvorbis() {
	signal "$2" "$3" "$work/in.wav"
	sox -D "$work/in.wav" -C "$4" "$1.ogg"
	sox -D "$1.ogg" -t raw -e signed-integer -b 16 -L "$1.pcm"
}

# ffvorbis <name> <rate> <channels> <quality>
ffvorbis() {
	signal "$2" "$3" "$work/in.wav"
	ffmpeg -v error -y -i "$work/in.wav" -c:a vorbis -strict experimental -q:a "$4" -fflags +bitexact -flags:a +bitexact "$1.ogg"
	sox -D "$1.ogg" -t raw -e signed-integer -b 16 -L "$1.pcm"
}

libvorbis mono-8000 8000 1 3
libvorbis mono-11025-q0 11025 1 0
libvorbis mono-16000 16000 1 5
libvorbis stereo-22050 22050 2 4
libvorbis stereo-32000 32000 2 6
libvorbis stereo-44100-q10 44100 2 10
libvorbis stereo-48000-qlow 48000 2 -1
libvorbis 6ch-48000 48000 6 3
libvorbis mono-96000 96000 1 3
ffvorbis ffmpeg-stereo-44100 44100 2 5
