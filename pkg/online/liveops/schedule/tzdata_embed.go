//go:build !android && (!darwin || ios)

package schedule

// Embed IANA time zone data so minimal server containers, iOS, Windows, Linux and WebAssembly resolve zones without host zoneinfo. Android and macOS are excluded because Go's time package reads the system tzdata directly on both (time/zoneinfo_android.go and /usr/share/zoneinfo via time/zoneinfo_unix.go), so embedding would only add about 450 KB to every APK/AAB and macOS binary.
import _ "time/tzdata"
