package handlers

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/syeo66/subsoxy/errors"
	"github.com/syeo66/subsoxy/logsafe"
	"github.com/syeo66/subsoxy/models"
	"github.com/syeo66/subsoxy/shuffle"
)

const MaxSongIDLength = 255

// Shuffle constants
const (
	DefaultShuffleSize = 50
	MaxShuffleSize     = 10000
)

// Subsonic API error codes
const (
	SubsonicErrorGeneric          = 0
	SubsonicErrorMissingParameter = 10
)

// SongOrderer returns song ids in a smoother order for playing one after the other, holding
// exactly the ids it was given, with where each song should start and end when it's mixed
// into the next if that's known. An error means the order is unknown.
type SongOrderer func(ctx context.Context, ids []string) ([]models.OrderedSong, error)

type Handler struct {
	logger  *logrus.Logger
	shuffle *shuffle.Service
	orderer SongOrderer
}

func New(logger *logrus.Logger, shuffleService *shuffle.Service) *Handler {
	return &Handler{
		logger:  logger,
		shuffle: shuffleService,
	}
}

// SetSongOrderer makes getRandomSongs return its songs in the order the orderer gives, so each
// song flows into the next, with the orderer's fade times (smartFadeIn/smartFadeOut). Without
// one, or when it fails, the weighted shuffle order is kept, without fade times.
// It must be set before the handler serves requests.
func (h *Handler) SetSongOrderer(orderer SongOrderer) {
	h.orderer = orderer
}

// orderSongs re-orders songs with the song orderer, if there is one, and sets their fade
// times. The songs are returned as they are when it fails or gives anything but the same songs.
func (h *Handler) orderSongs(ctx context.Context, userID string, songs []models.Song) []models.Song {
	if h.orderer == nil || len(songs) < 2 {
		return songs
	}

	ids := make([]string, len(songs))
	byID := make(map[string]models.Song, len(songs))
	for i, song := range songs {
		ids[i] = song.ID
		byID[song.ID] = song
	}

	ordered, err := h.orderer(ctx, ids)
	if err != nil {
		h.logger.WithError(err).WithField("userID", logsafe.String(userID)).
			Debug("Could not order shuffled songs, keeping the shuffle order")
		return songs
	}
	if len(ordered) != len(songs) || len(byID) != len(songs) {
		return songs
	}

	result := make([]models.Song, len(ordered))
	for i, o := range ordered {
		song, ok := byID[o.ID]
		if !ok {
			return songs
		}
		song.Fade = o.Fade
		result[i] = song
		delete(byID, o.ID)
	}
	return result
}

// ValidateSongID validates song ID format and length
func ValidateSongID(songID string) error {
	if len(songID) == 0 {
		return errors.ErrMissingParameter.WithContext("parameter", "songID")
	}
	if len(songID) > MaxSongIDLength {
		return errors.ErrInvalidInput.WithContext("field", "songID").WithContext("length", len(songID)).WithContext("max_length", MaxSongIDLength)
	}
	return nil
}

// Response formats, named as in the Subsonic "f" parameter
const (
	FormatXML   = "xml"
	FormatJSON  = "json"
	FormatJSONP = "jsonp"
)

// MaxJSONPCallbackLength bounds the JSONP callback name, which is echoed into the response
const MaxJSONPCallbackLength = 100

// jsonpCallbackPattern matches a JavaScript identifier, or several joined by dots
// (e.g. "app.onSongs"), so the callback can't inject anything else into the response
var jsonpCallbackPattern = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(\.[A-Za-z_$][A-Za-z0-9_$]*)*$`)

// responseFormat is how a response is encoded, as the request's "f" parameter asks
type responseFormat struct {
	name     string // FormatXML, FormatJSON or FormatJSONP
	callback string // Function the JSONP response calls
}

// requestFormat returns the format the request asks for. As in the Subsonic API, a missing or
// unknown "f" means XML. ok is false for JSONP without a usable "callback", which is left to
// upstream to answer.
func requestFormat(r *http.Request) (format responseFormat, ok bool) {
	switch r.FormValue("f") {
	case FormatJSON:
		return responseFormat{name: FormatJSON}, true
	case FormatJSONP:
		callback := r.FormValue("callback")
		if len(callback) > MaxJSONPCallbackLength || !jsonpCallbackPattern.MatchString(callback) {
			return responseFormat{}, false
		}
		return responseFormat{name: FormatJSONP, callback: callback}, true
	default:
		return responseFormat{name: FormatXML}, true
	}
}

// writeSubsonicResponse writes a Subsonic response envelope in the given format. Exactly one
// of songs and subsonicErr is used: a non-nil subsonicErr makes it a failed response.
// Subsonic clients read failures from the envelope, so the HTTP status is always 200.
func writeSubsonicResponse(w http.ResponseWriter, format responseFormat, songs []models.Song, subsonicErr *models.XMLError) error {
	status := "ok"
	if subsonicErr != nil {
		status = "failed"
	}

	children := make([]models.Child, len(songs))
	for i, song := range songs {
		children[i] = models.NewChild(song)
	}

	if format.name == FormatXML {
		xmlResponse := models.XMLSubsonicResponse{
			Xmlns:   models.SubsonicXMLNamespace,
			Status:  status,
			Version: models.SubsonicAPIVersion,
			Error:   subsonicErr,
		}
		if subsonicErr == nil {
			xmlResponse.RandomSongs = &models.XMLRandomSongs{Song: children}
		}

		w.Header().Set("Content-Type", "application/xml")
		w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>`))
		return xml.NewEncoder(w).Encode(xmlResponse)
	}

	body := map[string]interface{}{
		"status":  status,
		"version": models.SubsonicAPIVersion,
	}
	if subsonicErr != nil {
		body["error"] = map[string]interface{}{
			"code":    subsonicErr.Code,
			"message": subsonicErr.Message,
		}
	} else {
		body["randomSongs"] = map[string]interface{}{
			"song": children,
		}
	}

	if format.name == FormatJSONP {
		encoded, err := json.Marshal(map[string]interface{}{"subsonic-response": body})
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/javascript")
		// A script response, so it's never sniffed as anything else, whatever the security
		// headers middleware is set to
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, err = w.Write([]byte(format.callback + "(" + string(encoded) + ");"))
		return err
	}

	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(map[string]interface{}{"subsonic-response": body})
}

// writeSubsonicError writes a failed Subsonic response with the given error code and message
func (h *Handler) writeSubsonicError(w http.ResponseWriter, format responseFormat, code int, message string) {
	if err := writeSubsonicResponse(w, format, nil, &models.XMLError{Code: code, Message: message}); err != nil {
		h.logger.WithError(err).Error("Failed to encode Subsonic error response")
	}
}

func (h *Handler) HandleShuffle(w http.ResponseWriter, r *http.Request, endpoint string) bool {
	format, ok := requestFormat(r)
	if !ok {
		h.logger.Debug("Shuffle request asks for JSONP without a usable callback, forwarding to upstream")
		return false
	}

	// Extract user ID from request
	userID := r.FormValue("u")
	if userID == "" {
		h.logger.WithError(errors.ErrMissingParameter.WithContext("parameter", "u")).
			Warn("Shuffle request missing user ID")
		h.writeSubsonicError(w, format, SubsonicErrorMissingParameter, "Required parameter is missing: u")
		return true
	}

	sizeStr := r.FormValue("size")
	size := DefaultShuffleSize
	if sizeStr != "" {
		parsedSize, err := strconv.Atoi(sizeStr)
		if err != nil {
			validationErr := errors.ErrInvalidInput.WithContext("field", "size").
				WithContext("value", sizeStr)
			h.logger.WithError(validationErr).Warn("Invalid size parameter")
			h.writeSubsonicError(w, format, SubsonicErrorGeneric, "Invalid size parameter")
			return true
		}
		if parsedSize > 0 { // Only use valid positive sizes, otherwise keep default
			// Larger requests are served at the maximum rather than rejected
			size = min(parsedSize, MaxShuffleSize)
		}
	}

	// Songs aren't stored with their music folder, so upstream answers folder-limited requests
	if r.FormValue("musicFolderId") != "" {
		h.logger.WithField("userID", logsafe.String(userID)).Debug("Shuffle request limited to a music folder, forwarding to upstream")
		return false
	}

	filter := shuffle.Filter{Genre: r.FormValue("genre")}
	for _, param := range []struct {
		name   string
		target *int
	}{{"fromYear", &filter.FromYear}, {"toYear", &filter.ToYear}} {
		value := r.FormValue(param.name)
		if value == "" {
			continue
		}
		year, err := strconv.Atoi(value)
		if err != nil {
			validationErr := errors.ErrInvalidInput.WithContext("field", param.name).
				WithContext("value", logsafe.String(value))
			h.logger.WithError(validationErr).Warn("Invalid year parameter")
			h.writeSubsonicError(w, format, SubsonicErrorGeneric, "Invalid "+param.name+" parameter")
			return true
		}
		*param.target = year
	}
	// A range given newest first, as some clients do for decades, means the same years
	if filter.FromYear != 0 && filter.ToYear != 0 && filter.FromYear > filter.ToYear {
		filter.FromYear, filter.ToYear = filter.ToYear, filter.FromYear
	}

	// Until the user's library has been synced there's nothing to shuffle locally, e.g. right
	// after their first request, so upstream answers with its own random songs
	hasSongs, err := h.shuffle.HasSongs(userID)
	if err != nil {
		h.logger.WithError(err).WithField("userID", logsafe.String(userID)).Warn("Failed to check for synced songs, forwarding shuffle request to upstream")
		return false
	}
	if !hasSongs {
		h.logger.WithField("userID", logsafe.String(userID)).Info("No synced songs for user yet, forwarding shuffle request to upstream")
		return false
	}

	songs, err := h.shuffle.GetWeightedShuffledSongs(r.Context(), userID, size, filter)
	if err != nil {
		// Nobody is left to answer when the client gave up
		if r.Context().Err() != nil {
			h.logger.WithField("userID", logsafe.String(userID)).Debug("Shuffle request cancelled by client")
			return true
		}
		h.logger.WithError(err).WithField("userID", logsafe.String(userID)).Error("Failed to get weighted shuffled songs")
		h.writeSubsonicError(w, format, SubsonicErrorGeneric, "Internal server error")
		return true
	}

	songs = h.orderSongs(r.Context(), userID, songs)

	// Once encoding has started part of the body may be written, so a failure can only be logged
	if err := writeSubsonicResponse(w, format, songs, nil); err != nil {
		encodeErr := errors.Wrap(err, errors.CategoryServer, "RESPONSE_ENCODING_FAILED", "failed to encode shuffle response").
			WithContext("format", format.name).
			WithContext("size", size).
			WithContext("song_count", len(songs)).
			WithContext("userID", userID)
		h.logger.WithError(encodeErr).Error("Failed to encode shuffle response")
		return true
	}

	h.logger.WithFields(logrus.Fields{
		"size":     size,
		"returned": len(songs),
		"userID":   logsafe.String(userID),
	}).Info("Served weighted shuffle request")

	return true
}

// clientTime returns the optional "time" parameter (milliseconds since the epoch) at the
// same position as the scrobbled id, as the client sent it (by its own clock, possibly in
// the future), or nil if there's none.
func clientTime(times []string, i int) *time.Time {
	if i >= len(times) {
		return nil
	}
	ms, err := strconv.ParseInt(times[i], 10, 64)
	if err != nil || ms <= 0 {
		return nil
	}
	t := time.UnixMilli(ms)
	return &t
}

// scrobbleTime returns when a scrobbled song was played: the optional "time" parameter
// (milliseconds since the epoch) at the same position as its id, or now. Times in the
// future are clamped to now.
func scrobbleTime(times []string, i int, now time.Time) time.Time {
	if t := clientTime(times, i); t != nil && t.Before(now) {
		return *t
	}
	return now
}

// HandleReportPlayback passes an OpenSubsonic reportPlayback on to skip detection: a song
// that is playing (or starting) may be one the client didn't send a "now playing" scrobble
// for, see shuffle.Service.ProcessPlaybackStart. Paused and stopped reports, and podcasts,
// change nothing. The request is always forwarded.
func (h *Handler) HandleReportPlayback(w http.ResponseWriter, r *http.Request, endpoint string, processPlaybackStart func(userID, client, songID string)) bool {
	userID := r.FormValue("u")
	songID := r.FormValue("mediaId")
	state := r.FormValue("state")
	if userID == "" || r.FormValue("mediaType") != "song" || (state != "playing" && state != "starting") {
		return false
	}
	if err := ValidateSongID(songID); err != nil {
		h.logger.WithError(err).Warn("Invalid media ID in reportPlayback request")
		return false
	}
	processPlaybackStart(userID, r.FormValue("c"), songID)
	return false
}

func (h *Handler) HandleScrobble(w http.ResponseWriter, r *http.Request, endpoint string, recordFunc func(userID, songID, eventType string, at time.Time), setLastPlayed func(string, string), processScrobbleFunc func(userID, client, songID string, isSubmission bool, clientTime *time.Time) bool) bool {
	userID := r.FormValue("u") // Also parses the form if that hasn't happened yet
	songIDs := r.Form["id"]
	times := r.Form["time"]

	if userID == "" {
		h.logger.WithError(errors.ErrMissingParameter.WithContext("parameter", "u")).
			Warn("Scrobble request missing user ID")
		return false
	}

	if len(songIDs) == 0 || songIDs[0] == "" {
		h.logger.WithError(errors.ErrMissingParameter.WithContext("parameter", "id")).
			Warn("Scrobble request missing song ID")
		return false
	}

	// The Subsonic API treats a scrobble without "submission" as a submission
	isSubmission := r.FormValue("submission") != "false"
	client := r.FormValue("c")
	sanitizedUserID := logsafe.String(userID)
	now := time.Now()

	// A client may send several songs at once, e.g. plays it queued while offline
	for i, songID := range songIDs {
		if err := ValidateSongID(songID); err != nil {
			h.logger.WithError(err).Warn("Invalid song ID in scrobble request")
			continue
		}
		sanitizedSongID := logsafe.String(songID)

		// Process pending songs first (may mark earlier songs as skipped)
		// Returns true if this is a new play event, false if it's a duplicate
		// With the client's time as sent: skip detection compares it with the time of the
		// player's previous scrobble, by the same clock
		shouldRecord := processScrobbleFunc(userID, client, songID, isSubmission, clientTime(times, i))

		if isSubmission && shouldRecord {
			recordFunc(userID, songID, "play", scrobbleTime(times, i, now))
			setLastPlayed(userID, songID)
			h.logger.WithFields(logrus.Fields{
				"song_id": sanitizedSongID,
				"user_id": sanitizedUserID,
			}).Debug("Recorded play event and processed pending songs")
		} else if isSubmission {
			h.logger.WithFields(logrus.Fields{
				"song_id": sanitizedSongID,
				"user_id": sanitizedUserID,
			}).Debug("Skipped duplicate play event for same song")
		} else {
			h.logger.WithFields(logrus.Fields{
				"song_id": sanitizedSongID,
				"user_id": sanitizedUserID,
			}).Debug("Processed scrobble without submission and handled pending songs")
		}
	}

	return false
}

func (h *Handler) HandleDebug(w http.ResponseWriter, r *http.Request, endpoint string) bool {
	userID := r.FormValue("u")
	if userID == "" {
		h.logger.WithError(errors.ErrMissingParameter.WithContext("parameter", "u")).
			Warn("Debug request missing user ID")
		http.Error(w, "Missing user parameter", http.StatusBadRequest)
		return true
	}

	// Get optional reference song ID for similarity weight calculation
	referenceSongID := r.FormValue("id")

	songs, err := h.shuffle.GetAllSongsWithWeights(userID)
	if err != nil {
		h.logger.WithError(err).WithField("userID", logsafe.String(userID)).Error("Failed to get songs for debug")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return true
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The page relies on an inline <style> block and style attributes, which the
	// global CSP (default-src 'self') blocks. Allow inline styles only; no scripts.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")

	// Determine the song to use for similarity lookup:
	// explicit reference ID > last played track
	similarityBaseSongID := referenceSongID
	if similarityBaseSongID == "" {
		if lp := h.shuffle.GetLastPlayedSong(userID); lp != nil {
			similarityBaseSongID = lp.ID
		}
	}
	var similarSongs map[string]float64
	if similarityBaseSongID != "" {
		similarSongs = h.shuffle.GetSimilarSongsForDebug(r.Context(), userID, similarityBaseSongID)
	}

	// Build reference song info for display
	referenceSongInfo := "None (using current last played track)"
	if referenceSongID != "" {
		for _, sw := range songs {
			if sw.Song.ID == referenceSongID {
				referenceSongInfo = html.EscapeString(sw.Song.Title + " - " + sw.Song.Artist)
				break
			}
		}
	}

	escapedUserID := html.EscapeString(logsafe.String(userID))

	var page strings.Builder
	page.WriteString(`<!DOCTYPE html>
<html>
<head>
	<meta charset="UTF-8">
	<title>Subsoxy Debug - User: ` + escapedUserID + `</title>
	<style>
		body { font-family: Arial, sans-serif; margin: 20px; background-color: #f5f5f5; }
		h1 { color: #333; }
		table { border-collapse: collapse; width: 100%; background-color: white; box-shadow: 0 2px 4px rgba(0,0,0,0.1); }
		th, td { border: 1px solid #ddd; padding: 12px; text-align: left; }
		th { background-color: #4CAF50; color: white; position: sticky; top: 0; }
		tr:nth-child(even) { background-color: #f2f2f2; }
		tr:hover { background-color: #ddd; }
		.num { text-align: right; font-family: monospace; }
		.date { font-family: monospace; font-size: 0.9em; }
		.never { color: #999; font-style: italic; }
		.high-weight { background-color: #c8e6c9; }
		.medium-weight { background-color: #fff9c4; }
		.low-weight { background-color: #ffccbc; }
		.reference-track { background-color: #bbdefb; font-weight: bold; border-left: 4px solid #2196F3; }
		.info { margin: 20px 0; padding: 15px; background-color: #e3f2fd; border-left: 4px solid #2196F3; }
		.song-id-link { color: #1976D2; text-decoration: none; cursor: pointer; }
		.song-id-link:hover { text-decoration: underline; }
	</style>
</head>
<body>
	<h1>Subsoxy Debug - User: ` + escapedUserID + `</h1>
	<div class="info">
		<strong>Total Songs:</strong> ` + strconv.Itoa(len(songs)) + `<br>
		<strong>Reference Track:</strong> ` + referenceSongInfo + `<br>
		<strong>Weight Calculation:</strong> Base Weight × Time Weight × Play/Skip Weight (Bayesian) × Artist Weight × Similarity Weight<br>
		<strong>Play/Skip Method:</strong> Empirical Bayesian Beta-Binomial (α, β calculated from user's listening patterns; fallback: α=2.0, β=2.0)<br>
		<strong>Similarity Weight:</strong> ` + func() string {
		if len(similarSongs) > 0 {
			return strconv.Itoa(len(similarSongs)) + " acoustically similar songs found (AudioMuse-AI)"
		}
		return "Not available (AudioMuse-AI plugin not detected on upstream)"
	}() + `<br>
		<strong>Color Legend:</strong>
		<span style="background-color: #c8e6c9; padding: 2px 6px;">High (≥2.0)</span>
		<span style="background-color: #fff9c4; padding: 2px 6px;">Medium (1.0-2.0)</span>
		<span style="background-color: #ffccbc; padding: 2px 6px;">Low (&lt;1.0)</span>
		<span style="background-color: #bbdefb; padding: 2px 6px; font-weight: bold;">Reference Track</span>
	</div>
	<table>
		<thead>
			<tr>
				<th>Song ID</th>
				<th>Title</th>
				<th>Artist</th>
				<th>Album</th>
				<th class="num">Duration (s)</th>
				<th class="num">Play Count</th>
				<th class="num">Adjusted Plays</th>
				<th class="num">Skip Count</th>
				<th class="num">Adjusted Skips</th>
				<th>Last Played</th>
				<th>Last Skipped</th>
				<th class="num">Time Weight</th>
				<th class="num">Play/Skip Weight</th>
				<th class="num">Artist Weight</th>
				<th class="num">Similarity Weight</th>
				<th class="num">Final Weight</th>
			</tr>
		</thead>
		<tbody>
`)

	artistStats := h.shuffle.LoadArtistStats(userID)
	for _, songWeight := range songs {
		song := songWeight.Song

		// Format dates
		lastPlayed := `<span class="never">Never</span>`
		if !song.LastPlayed.IsZero() {
			lastPlayed = `<span class="date">` + song.LastPlayed.Format("2006-01-02 15:04:05") + `</span>`
		}

		lastSkipped := `<span class="never">Never</span>`
		if !song.LastSkipped.IsZero() {
			lastSkipped = `<span class="date">` + song.LastSkipped.Format("2006-01-02 15:04:05") + `</span>`
		}

		// Calculate individual weight components
		timeWeight, playSkipWeight, artistWeight, similarityWeight := h.shuffle.GetWeightComponents(userID, song, artistStats, similarSongs)

		// Recalculate final weight with all components
		finalWeight := 1.0 * timeWeight * playSkipWeight * artistWeight * similarityWeight

		// Determine row class based on final weight
		rowClass := ""
		isReferenceTrack := referenceSongID != "" && song.ID == referenceSongID

		if isReferenceTrack {
			rowClass = " class=\"reference-track\""
		} else if finalWeight >= 2.0 {
			rowClass = " class=\"high-weight\""
		} else if finalWeight >= 1.0 {
			rowClass = " class=\"medium-weight\""
		} else {
			rowClass = " class=\"low-weight\""
		}

		// Build clickable song ID link. Credentials are deliberately left out of the URL;
		// the browser resends Basic auth credentials on its own.
		linkQuery := url.Values{"u": {userID}, "id": {song.ID}}
		songIDLink := `<a class="song-id-link" href="?` + html.EscapeString(linkQuery.Encode()) + `">` + html.EscapeString(song.ID) + `</a>`

		page.WriteString(`<tr` + rowClass + `>
				<td>` + songIDLink + `</td>
				<td>` + html.EscapeString(song.Title) + `</td>
				<td>` + html.EscapeString(song.Artist) + `</td>
				<td>` + html.EscapeString(song.Album) + `</td>
				<td class="num">` + strconv.Itoa(song.Duration) + `</td>
				<td class="num">` + strconv.Itoa(song.PlayCount) + `</td>
				<td class="num">` + strconv.FormatFloat(song.AdjustedPlays, 'f', 3, 64) + `</td>
				<td class="num">` + strconv.Itoa(song.SkipCount) + `</td>
				<td class="num">` + strconv.FormatFloat(song.AdjustedSkips, 'f', 3, 64) + `</td>
				<td>` + lastPlayed + `</td>
				<td>` + lastSkipped + `</td>
				<td class="num">` + strconv.FormatFloat(timeWeight, 'f', 4, 64) + `</td>
				<td class="num">` + strconv.FormatFloat(playSkipWeight, 'f', 4, 64) + `</td>
				<td class="num">` + strconv.FormatFloat(artistWeight, 'f', 4, 64) + `</td>
				<td class="num">` + strconv.FormatFloat(similarityWeight, 'f', 4, 64) + `</td>
				<td class="num">` + strconv.FormatFloat(finalWeight, 'f', 4, 64) + `</td>
			</tr>
`)
	}

	page.WriteString(`		</tbody>
	</table>
</body>
</html>`)

	w.Write([]byte(page.String()))

	h.logger.WithFields(logrus.Fields{
		"userID":          logsafe.String(userID),
		"songCount":       len(songs),
		"referenceSongID": logsafe.String(referenceSongID),
	}).Info("Served debug request")

	return true
}
