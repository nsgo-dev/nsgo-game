### Added

- `sound`: `Music.PlayLoopedRange(src, loopStart, loopEnd, fade)` returns to the loop start at a loop end before the file's end, through NSGo's `audio.PlayerOptions.LoopEnd` and in the real-time software mixer, so looping AAC and MP3 music skips its encoder padding (#4583).
