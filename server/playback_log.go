package server

import (
	"net/http"
	"strings"

	"github.com/sirupsen/logrus"

	"github.com/syeo66/subsoxy/logsafe"
)

// playbackParams are the parameters worth seeing when working out how a client reports
// playback. Never the credentials (p, t, s).
var playbackParams = map[string][]string{
	"scrobble":       {"id", "time", "submission"},
	"reportPlayback": {"mediaId", "mediaType", "state", "positionMs", "playbackRate", "ignoreScrobble"},
	"getNowPlaying":  nil,
}

// logPlayback logs a request to an endpoint a client can report playback with, at info
// level, so it's visible without -log-level debug. Only /rest/scrobble is acted on (see
// docs/how-it-works.md): this shows what a client sends there, and what else it sends that
// is passed through. It must run after the form is parsed.
func (ps *ProxyServer) logPlayback(r *http.Request, endpoint string) {
	name := strings.TrimPrefix(endpoint, "/rest/")
	params, ok := playbackParams[name]
	if !ok || name == endpoint {
		return
	}

	fields := logrus.Fields{
		"endpoint": logsafe.String(endpoint),
		"user":     logsafe.Username(r.FormValue("u")),
		"client":   logsafe.String(r.FormValue("c")),
		"handled":  name == "scrobble", // reportPlayback and the rest are only forwarded
	}
	for _, param := range params {
		// Repeated (several songs in one scrobble) values are all shown
		values := make([]string, 0, len(r.Form[param]))
		for _, v := range r.Form[param] {
			values = append(values, logsafe.String(v))
		}
		if len(values) > 0 {
			fields[param] = strings.Join(values, ",")
		}
	}

	ps.logger.WithFields(fields).Info("Playback request")
}
