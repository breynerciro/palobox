package spotdl

import (
	"strings"
	"testing"
)

func TestDownloadURL(t *testing.T) {
	ok := map[string]string{
		"https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC":                  "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
		" https://open.spotify.com/intl-es/track/4uLU6hMCjMI75M1A2tKUQC?si=abc ": "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
		"https://open.spotify.com/album/1ATL5GLyefJaxhQzSPVrLX#frag":             "https://open.spotify.com/album/1ATL5GLyefJaxhQzSPVrLX",
		"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M":               "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M",
		"https://open.spotify.com/artist/06HL4z0CvFAxyc27GXpf02":                 "https://open.spotify.com/artist/06HL4z0CvFAxyc27GXpf02",
		// YouTube: video normal o acortado, aunque traiga seguimiento; manda el video si hay lista.
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                      "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtube.com/watch?v=dQw4w9WgXcQ&si=abc&t=42":              "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://music.youtube.com/watch?v=dQw4w9WgXcQ":                    "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PL1234567890abc": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://music.youtube.com/watch?list=OLAK5uy_abcdefghijklmnop":    "https://www.youtube.com/playlist?list=OLAK5uy_abcdefghijklmnop",
		" https://youtu.be/dQw4w9WgXcQ?si=abc ":                            "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://www.youtube.com/playlist?list=PL1234567890abcdef":         "https://www.youtube.com/playlist?list=PL1234567890abcdef",
		"https://music.youtube.com/playlist?list=OLAK5uy_abcdefghijklmnop": "https://www.youtube.com/playlist?list=OLAK5uy_abcdefghijklmnop",
		"https://www.youtube.com/playlist?si=x&list=PL1234567890abcdef":    "https://www.youtube.com/playlist?list=PL1234567890abcdef",
	}
	for raw, want := range ok {
		if got, err := downloadURL(raw); err != nil || got != want {
			t.Errorf("downloadURL(%q) = %q, %v; quiero %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"",
		"http://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
		"https://open.spotify.com.evil.example/track/4uLU6hMCjMI75M1A2tKUQC",
		"https://evil.example/open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
		"https://open.spotify.com/track/corto",
		"https://open.spotify.com/episode/4uLU6hMCjMI75M1A2tKUQC",
		"https://open.spotify.com/search/daft%20punk",
		"daft punk - one more time",
		"https://open.spotify.com/track/" + strings.Repeat("a", 600),
		"https://www.youtube.com/watch?v=corto",
		"https://www.youtube.com/shorts/dQw4w9WgXcQ", // Shorts no
		"https://www.youtube.com/live/dQw4w9WgXcQ",   // directos no
		"https://www.youtube.com/@canal",             // canales no
		"https://www.youtube.com/playlist?list=corta",
		"https://youtube.com.evil.example/watch?v=dQw4w9WgXcQ",
		"https://evil.example/watch?v=dQw4w9WgXcQ",
	} {
		if got, err := downloadURL(raw); err == nil {
			t.Errorf("downloadURL(%q) debía fallar, dio %q", raw, got)
		}
	}
}
