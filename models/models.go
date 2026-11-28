package models

import (
	"encoding/xml"
	"net/http"
	"time"
)

// How subsoxy identifies itself in Subsonic API calls and responses
const (
	SubsonicAPIVersion = "1.15.0"
	ClientName         = "subsoxy"
	// XML namespace of Subsonic responses
	SubsonicXMLNamespace = "http://subsonic.org/restapi"
)

// SubsonicErrorWrongCredentials is the Subsonic error code for a wrong username or password.
// Other failed responses (41 for token auth upstream can't verify, 0 for a server fault, ...)
// say nothing about whether the credentials are right.
const SubsonicErrorWrongCredentials = 40

// SubsonicErrorTokenAuthNotSupported is the Subsonic error code for token authentication the
// server can't verify
const SubsonicErrorTokenAuthNotSupported = 41

// SubsonicErrorNotFound is the Subsonic error code for requested data that doesn't exist
const SubsonicErrorNotFound = 70

type Song struct {
	ID            string    `json:"id" xml:"id,attr"`
	Title         string    `json:"title" xml:"title,attr"`
	Artist        string    `json:"artist" xml:"artist,attr"`
	Album         string    `json:"album" xml:"album,attr"`
	Duration      int       `json:"duration" xml:"duration,attr"`
	LastPlayed    time.Time `json:"lastPlayed" xml:"lastPlayed,attr"`
	LastSkipped   time.Time `json:"lastSkipped" xml:"lastSkipped,attr"`
	PlayCount     int       `json:"playCount" xml:"playCount,attr"`
	SkipCount     int       `json:"skipCount" xml:"skipCount,attr"`
	AdjustedPlays float64   `json:"adjustedPlays" xml:"adjustedPlays,attr"`
	AdjustedSkips float64   `json:"adjustedSkips" xml:"adjustedSkips,attr"`
	IsDir         bool      `json:"isDir" xml:"isDir,attr"`
	Name          string    `json:"name" xml:"name,attr"`
	CoverArt      string    `json:"coverArt,omitempty" xml:"coverArt,attr,omitempty"`
	Genre         string    `json:"genre,omitempty" xml:"genre,attr,omitempty"`
	Year          int       `json:"year,omitempty" xml:"year,attr,omitempty"`
	AlbumID       string    `json:"albumId,omitempty" xml:"albumId,attr,omitempty"`
	ArtistID      string    `json:"artistId,omitempty" xml:"artistId,attr,omitempty"`
	Track         int       `json:"track,omitempty" xml:"track,attr,omitempty"`
	DiscNumber    int       `json:"discNumber,omitempty" xml:"discNumber,attr,omitempty"`
	Suffix        string    `json:"suffix,omitempty" xml:"suffix,attr,omitempty"`
	ContentType   string    `json:"contentType,omitempty" xml:"contentType,attr,omitempty"`
	BitRate       int       `json:"bitRate,omitempty" xml:"bitRate,attr,omitempty"`
	Size          int64     `json:"size,omitempty" xml:"size,attr,omitempty"`
	// Where the song starts and ends when it's mixed into its neighbours, if AudioMuse-AI
	// ordered it (see SmartFade). Only for the answer to a client, never stored.
	Fade *SmartFade `json:"-" xml:"-"`
}

// SmartFade is where a song should start (In) and end (Out) when it's mixed into the songs
// before and after it, in seconds from the start of the file, as AudioMuse-AI's smart fade
// gives them. A client fades into the next song shortly before Out.
type SmartFade struct {
	In  float64
	Out float64
}

// OrderedSong is a song id in a smart fade order, with its fade times if they're known
type OrderedSong struct {
	ID   string
	Fade *SmartFade
}

// Child is a song as returned to Subsonic clients: the API's Child type, without the play
// statistics Song carries for weighting
type Child struct {
	ID          string `json:"id" xml:"id,attr"`
	IsDir       bool   `json:"isDir" xml:"isDir,attr"`
	Title       string `json:"title" xml:"title,attr"`
	Album       string `json:"album,omitempty" xml:"album,attr,omitempty"`
	Artist      string `json:"artist,omitempty" xml:"artist,attr,omitempty"`
	Track       int    `json:"track,omitempty" xml:"track,attr,omitempty"`
	DiscNumber  int    `json:"discNumber,omitempty" xml:"discNumber,attr,omitempty"`
	Year        int    `json:"year,omitempty" xml:"year,attr,omitempty"`
	Genre       string `json:"genre,omitempty" xml:"genre,attr,omitempty"`
	CoverArt    string `json:"coverArt,omitempty" xml:"coverArt,attr,omitempty"`
	Size        int64  `json:"size,omitempty" xml:"size,attr,omitempty"`
	ContentType string `json:"contentType,omitempty" xml:"contentType,attr,omitempty"`
	Suffix      string `json:"suffix,omitempty" xml:"suffix,attr,omitempty"`
	Duration    int    `json:"duration,omitempty" xml:"duration,attr,omitempty"`
	BitRate     int    `json:"bitRate,omitempty" xml:"bitRate,attr,omitempty"`
	AlbumID     string `json:"albumId,omitempty" xml:"albumId,attr,omitempty"`
	ArtistID    string `json:"artistId,omitempty" xml:"artistId,attr,omitempty"`
	Type        string `json:"type,omitempty" xml:"type,attr,omitempty"`
	// Not part of the Subsonic API: where the song starts and ends when it's mixed into the
	// songs before and after it, in seconds from the start of the file. Only on getRandomSongs
	// answers that AudioMuse-AI ordered, and always both (see SmartFade). 0 is a valid start.
	SmartFadeIn  *float64 `json:"smartFadeIn,omitempty" xml:"smartFadeIn,attr,omitempty"`
	SmartFadeOut *float64 `json:"smartFadeOut,omitempty" xml:"smartFadeOut,attr,omitempty"`
}

// NewChild returns the client-facing form of a song
func NewChild(song Song) Child {
	child := Child{
		ID:          song.ID,
		Title:       song.Title,
		Album:       song.Album,
		Artist:      song.Artist,
		Track:       song.Track,
		DiscNumber:  song.DiscNumber,
		Year:        song.Year,
		Genre:       song.Genre,
		CoverArt:    song.CoverArt,
		Size:        song.Size,
		ContentType: song.ContentType,
		Suffix:      song.Suffix,
		Duration:    song.Duration,
		BitRate:     song.BitRate,
		AlbumID:     song.AlbumID,
		ArtistID:    song.ArtistID,
		Type:        "music",
	}
	if song.Fade != nil {
		in, out := song.Fade.In, song.Fade.Out
		child.SmartFadeIn, child.SmartFadeOut = &in, &out
	}
	return child
}

type WeightedSong struct {
	Song   Song    `json:"song"`
	Weight float64 `json:"weight"`
}

type MusicFolder struct {
	ID   interface{} `json:"id"`
	Name string      `json:"name"`
}

type Artist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Index struct {
	Name    string   `json:"name"`
	Artists []Artist `json:"artist"`
}

type SubsonicResponse struct {
	SubsonicResponse struct {
		Status  string `json:"status"`
		Version string `json:"version"`
		Songs   struct {
			Song []Song `json:"song"`
		} `json:"songs,omitempty"`
		MusicFolders struct {
			MusicFolder []MusicFolder `json:"musicFolder"`
		} `json:"musicFolders,omitempty"`
		Indexes struct {
			Index []Index `json:"index"`
		} `json:"indexes,omitempty"`
		Directory struct {
			Child []Song `json:"child"`
		} `json:"directory,omitempty"`
	} `json:"subsonic-response"`
}

// ResponseStatus returns the response's status, "ok" on success
func (r *SubsonicResponse) ResponseStatus() string { return r.SubsonicResponse.Status }

// SearchResult3Response is the response to search3, of which library sync only reads songs
type SearchResult3Response struct {
	SubsonicResponse struct {
		Status        string `json:"status"`
		SearchResult3 struct {
			Song []Song `json:"song"`
		} `json:"searchResult3"`
	} `json:"subsonic-response"`
}

// ResponseStatus returns the response's status, "ok" on success
func (r *SearchResult3Response) ResponseStatus() string { return r.SubsonicResponse.Status }

type Hook func(w http.ResponseWriter, r *http.Request, endpoint string) bool

// SonicSimilarityResponse is the OpenSubsonic response for getSonicSimilarTracks / findSonicPath.
// Each sonicMatch entry contains a Child (entry) and a normalized similarity score (0.0–1.0).
type SonicSimilarityResponse struct {
	SubsonicResponse struct {
		Status string `json:"status"`
		Error  struct {
			Code int `json:"code"`
		} `json:"error"`
		SonicMatch []struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			Similarity float64 `json:"similarity"`
		} `json:"sonicMatch"`
	} `json:"subsonic-response"`
}

// XML response structures for Subsonic API
type XMLSubsonicResponse struct {
	XMLName     xml.Name        `xml:"subsonic-response"`
	Xmlns       string          `xml:"xmlns,attr,omitempty"`
	Status      string          `xml:"status,attr"`
	Version     string          `xml:"version,attr"`
	RandomSongs *XMLRandomSongs `xml:"randomSongs,omitempty"`
	Error       *XMLError       `xml:"error,omitempty"`
}

// XMLError is the error element of a failed Subsonic response
type XMLError struct {
	Code    int    `xml:"code,attr"`
	Message string `xml:"message,attr"`
}

// XMLRandomSongs is the randomSongs element getRandomSongs answers with
type XMLRandomSongs struct {
	XMLName xml.Name `xml:"randomSongs"`
	Song    []Child  `xml:"song"`
}
