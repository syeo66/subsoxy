package shuffle

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/syeo66/subsoxy/database"
	"github.com/syeo66/subsoxy/models"
)

// TestProcessPlaybackStart replays what Lumae sends (reportPlayback for every song, a
// scrobble only for plays) and what Voidweaver sends (a "now playing" scrobble, then
// reportPlayback only for a pause and the resume after it).
func TestProcessPlaybackStart(t *testing.T) {
	logger := logrus.New()
	logger.SetLevel(logrus.WarnLevel)
	db, err := database.New(filepath.Join(t.TempDir(), "test.db"), logger)
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	const user = "testuser"
	if err := db.StoreSongs(user, []models.Song{
		{ID: "a", Title: "A", Artist: "X", Album: "Y", Duration: 207},
		{ID: "b", Title: "B", Artist: "X", Album: "Y", Duration: 240},
		{ID: "c", Title: "C", Artist: "X", Album: "Y", Duration: 180},
		{ID: "d", Title: "D", Artist: "X", Album: "Y", Duration: 200},
	}); err != nil {
		t.Fatalf("Failed to store songs: %v", err)
	}

	type step struct {
		report     bool // reportPlayback with state=playing, otherwise a scrobble
		song       string
		submission bool
	}
	run := func(client string, steps []step) map[string]int {
		service := New(db, logger)
		skips := map[string]int{}
		record := func(_ string, song *models.Song, _ time.Time) { skips[song.ID]++ }
		for _, s := range steps {
			if s.report {
				service.ProcessPlaybackStart(user, client, s.song, record)
			} else {
				service.ProcessScrobbleAt(user, client, s.song, s.submission, nil, record)
			}
		}
		return skips
	}
	playing := func(song string) step { return step{report: true, song: song} }
	played := func(song string) step { return step{song: song, submission: true} }
	nowPlaying := func(song string) step { return step{song: song} }

	t.Run("Lumae: a song played to its threshold is no skip", func(t *testing.T) {
		skips := run("lumae", []step{
			// Start-up glitch and periodic reports repeat the same song
			playing("a"), playing("a"), playing("a"),
			played("a"),
			playing("a"),
			// Crossfade into b, then b paused and resumed, played
			playing("b"), playing("b"), played("b"), playing("b"),
			playing("c"),
		})
		if len(skips) != 0 {
			t.Errorf("expected no skips, got %v", skips)
		}
	})

	t.Run("Lumae: a song stopped before its scrobble is a skip", func(t *testing.T) {
		skips := run("lumae", []step{
			playing("a"), played("a"),
			// a again, paused and resumed, then skipped at 20 s
			playing("b"), playing("b"), playing("b"),
			playing("c"), playing("c"),
			playing("d"),
		})
		if skips["b"] != 1 || skips["c"] != 1 || len(skips) != 2 {
			t.Errorf("expected b and c skipped once, got %v", skips)
		}
	})

	t.Run("Voidweaver: a resume after the play doesn't make it a skip", func(t *testing.T) {
		skips := run("voidweaver", []step{
			nowPlaying("a"), played("a"),
			// Paused and resumed after the threshold: reportPlayback playing for a
			playing("a"),
			nowPlaying("b"),
			// Paused and resumed before the threshold, then skipped
			playing("b"),
			nowPlaying("c"),
		})
		if skips["b"] != 1 || len(skips) != 1 {
			t.Errorf("expected only b skipped, got %v", skips)
		}
	})

	t.Run("Players are told apart", func(t *testing.T) {
		service := New(db, logger)
		skips := map[string]int{}
		record := func(_ string, song *models.Song, _ time.Time) { skips[song.ID]++ }
		service.ProcessPlaybackStart(user, "lumae", "a", record)
		service.ProcessPlaybackStart(user, "voidweaver", "b", record)
		if len(skips) != 0 {
			t.Errorf("a song on another player is no skip, got %v", skips)
		}
	})
}
