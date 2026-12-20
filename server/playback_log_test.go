package server

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
)

func TestLogPlayback(t *testing.T) {
	logger, hook := logrustest.NewNullLogger()
	logger.SetLevel(logrus.InfoLevel)
	ps := &ProxyServer{logger: logger}

	request := func(path string, form url.Values) {
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		ps.parseForm(r)
		ps.logPlayback(r, strings.TrimSuffix(path, ".view"))
	}

	request("/rest/reportPlayback.view", url.Values{
		"u": {"alice"}, "c": {"Lumae"}, "p": {"secret"}, "t": {"token"}, "s": {"salt"},
		"mediaId": {"42"}, "state": {"paused"}, "positionMs": {"1500"}, "ignoreScrobble": {"false"},
	})
	request("/rest/scrobble", url.Values{
		"u": {"alice"}, "c": {"Lumae"}, "id": {"1", "2"}, "time": {"10", "20"}, "submission": {"false"},
	})
	request("/rest/scrobble", url.Values{"u": {"alice"}, "c": {"lumae"}, "id": {"3"}})
	request("/rest/getAlbum", url.Values{"u": {"alice"}, "id": {"1"}})

	entries := hook.AllEntries()
	if len(entries) != 3 {
		t.Fatalf("expected 3 playback log entries, got %d", len(entries))
	}

	report := entries[0].Data
	if report["handled"] != true || report["state"] != "paused" || report["mediaId"] != "42" ||
		report["ignoreScrobble"] != "false" || report["client"] != "Lumae" {
		t.Errorf("unexpected reportPlayback entry: %v", report)
	}
	for _, key := range []string{"p", "t", "s", "password", "token", "salt"} {
		if _, ok := report[key]; ok {
			t.Errorf("credential parameter %q was logged", key)
		}
	}

	scrobble := entries[1].Data
	if scrobble["handled"] != true || scrobble["id"] != "1,2" || scrobble["scrobble_time"] != "10,20" ||
		scrobble["submission"] != "false" {
		t.Errorf("unexpected scrobble entry: %v", scrobble)
	}

	if implicit := entries[2].Data; implicit["submission"] != "true (default)" {
		t.Errorf("a scrobble without submission should log the default, got %v", implicit)
	}
}
