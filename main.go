package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	bandcampHost     = "https://bandcamp.com"
	collectionAPI    = "https://bandcamp.com/api/fancollection/1/collection_items"
	defaultDownloads = "downloads"
	userAgent        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

// pagedata from bandcamp.com/username
type pageData struct {
	FanData struct {
		FanID int `json:"fan_id"`
	} `json:"fan_data"`
	CollectionData struct {
		LastToken string `json:"last_token"`
	} `json:"collection_data"`
}

// collection_items API response
type collectionResponse struct {
	Items []struct {
		ItemURL    string `json:"item_url"`
		AlbumTitle string `json:"album_title"`
		ArtistName string `json:"artist_name"`
		BandName   string `json:"band_name"`
	} `json:"items"`
	LastToken string `json:"last_token"`
}

// TralbumData track (from album page embed)
type trackInfo struct {
	TrackNum int    `json:"track_num"`
	Title    string `json:"title"`
	File     struct {
		MP3128 string `json:"mp3-128"`
	} `json:"file"`
}

func main() {
	username := flag.String("user", "", "Bandcamp username (e.g. andyh2)")
	dir := flag.String("dir", defaultDownloads, "Directory to save downloads")
	flag.Parse()

	if *username == "" {
		fmt.Fprintln(os.Stderr, "Usage: bcdl -user <username> [-dir downloads]")
		flag.PrintDefaults()
		os.Exit(1)
	}

	client := &http.Client{Timeout: 60 * time.Second}
	if err := run(client, *username, *dir); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(client *http.Client, username, downloadDir string) error {
	fmt.Printf("Fetching collection for %s...\n", username)

	albumURLs, err := fetchCollection(client, username)
	if err != nil {
		return fmt.Errorf("collection: %w", err)
	}

	if len(albumURLs) == 0 {
		fmt.Println("No albums found in collection.")
		return nil
	}

	fmt.Printf("Found %d album(s).\n", len(albumURLs))

	for i, item := range albumURLs {
		fmt.Printf("\n[%d/%d] %s - %s\n", i+1, len(albumURLs), item.ArtistName, item.AlbumTitle)
		if err := downloadAlbum(client, item.ItemURL, item.ArtistName, item.AlbumTitle, downloadDir); err != nil {
			fmt.Fprintf(os.Stderr, "  Skip: %v\n", err)
		}
	}

	return nil
}

func fetchCollection(client *http.Client, username string) ([]struct{ ItemURL, AlbumTitle, ArtistName string }, error) {
	fanURL := bandcampHost + "/" + username
	req, err := http.NewRequest("GET", fanURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fan page status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	// Extract data-blob from id="pagedata"
	rePagedata := regexp.MustCompile(`id="pagedata"[^>]*data-blob="([^"]+)"`)
	matches := rePagedata.FindSubmatch(body)
	if len(matches) < 2 {
		// Try unescaped or different attribute order
		rePagedata2 := regexp.MustCompile(`data-blob="([^"]+)"[^>]*id="pagedata"|id="pagedata"[^>]*data-blob='([^']+)'`)
		matches = rePagedata2.FindSubmatch(body)
	}
	if len(matches) < 2 {
		return nil, fmt.Errorf("could not find pagedata blob on fan page")
	}

	blob := string(matches[1])
	blob = strings.ReplaceAll(blob, "&quot;", `"`)
	blob = strings.ReplaceAll(blob, "&amp;", "&")
	blob = strings.ReplaceAll(blob, "&#39;", "'")

	var pd pageData
	if err := json.Unmarshal([]byte(blob), &pd); err != nil {
		return nil, fmt.Errorf("parse pagedata: %w", err)
	}

	fanID := pd.FanData.FanID
	if fanID == 0 {
		return nil, fmt.Errorf("fan_id not found in pagedata")
	}

	// Use token that fetches from the start (see SO: older_than_token)
	olderThan := fmt.Sprintf("%d::a::", time.Now().Unix())

	var all []struct{ ItemURL, AlbumTitle, ArtistName string }
	for {
		payload := map[string]interface{}{
			"fan_id":            fanID,
			"older_than_token":  olderThan,
			"count":              100,
		}
		body, _ := json.Marshal(payload)
		req, err := http.NewRequest("POST", collectionAPI, strings.NewReader(string(body)))
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		var cr collectionResponse
		if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("collection API: %w", err)
		}
		resp.Body.Close()

		for _, it := range cr.Items {
			if it.ItemURL == "" {
				continue
			}
			artist := it.ArtistName
			if artist == "" {
				artist = it.BandName
			}
			all = append(all, struct{ ItemURL, AlbumTitle, ArtistName string }{
				ItemURL:    it.ItemURL,
				AlbumTitle: it.AlbumTitle,
				ArtistName: artist,
			})
		}

		if cr.LastToken == "" || len(cr.Items) == 0 {
			break
		}
		olderThan = cr.LastToken
	}

	return all, nil
}

func downloadAlbum(client *http.Client, albumURL, artistName, albumTitle, downloadDir string) error {
	// Fallback: derive artist from album URL (e.g. vinylwilliams from vinylwilliams.bandcamp.com)
	if artistName == "" {
		if u, err := url.Parse(albumURL); err == nil && u.Host != "" {
			artistName = strings.TrimSuffix(u.Host, ".bandcamp.com")
		}
		if artistName == "" {
			artistName = "Unknown"
		}
	}
	req, err := http.NewRequest("GET", albumURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("album page status %d", resp.StatusCode)
	}

	albumHTML, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	tracks, err := extractTrackInfo(albumHTML)
	if err != nil {
		return err
	}
	if len(tracks) == 0 {
		return fmt.Errorf("no tracks found on album page")
	}

	// Sanitize dir names
	artistDir := sanitizeDir(artistName)
	albumDir := sanitizeDir(albumTitle)
	basePath := filepath.Join(downloadDir, artistDir, albumDir)
	if err := os.MkdirAll(basePath, 0755); err != nil {
		return err
	}

	albumOrigin := albumURL
	if u, err := url.Parse(albumURL); err == nil {
		albumOrigin = u.Scheme + "://" + u.Host
	}

	for _, tr := range tracks {
		streamURL := tr.File.MP3128
		if streamURL == "" {
			continue
		}
		title := html.UnescapeString(tr.Title)
		name := fmt.Sprintf("%02d %s.mp3", tr.TrackNum, sanitizeFilename(title))
		outPath := filepath.Join(basePath, name)
		if _, err := os.Stat(outPath); err == nil {
			fmt.Printf("  (exists) %s\n", name)
			continue
		}
		fmt.Printf("  Downloading %s\n", name)
		if err := downloadTrack(client, streamURL, albumOrigin, outPath); err != nil {
			fmt.Fprintf(os.Stderr, "    Failed: %v\n", err)
		}
	}

	return nil
}

// extractTrackInfo finds TralbumData or trackinfo in the album page HTML.
func extractTrackInfo(html []byte) ([]trackInfo, error) {
	// Bandcamp embeds either:
	//   var TralbumData = { ... "trackinfo": [ ... ] ... };
	//   or data-tralbum='...' with JSON
	//   or trackinfo : [ ... ]
	s := string(html)

	// Try data-tralbum first (JSON in attribute)
	dataTralbum := regexp.MustCompile(`data-tralbum="([^"]+)"`)
	if m := dataTralbum.FindStringSubmatch(s); len(m) > 1 {
		blob := m[1]
		blob = strings.ReplaceAll(blob, "&quot;", `"`)
		blob = strings.ReplaceAll(blob, "&amp;", "&")
		var data struct {
			TrackInfo []trackInfo `json:"trackinfo"`
		}
		if err := json.Unmarshal([]byte(blob), &data); err == nil && len(data.TrackInfo) > 0 {
			return data.TrackInfo, nil
		}
	}

	// Find trackinfo array in script (match balanced brackets)
	if idx := strings.Index(s, "trackinfo"); idx != -1 {
		start := strings.Index(s[idx:], "[")
		if start != -1 {
			start += idx
			depth := 0
			for i := start; i < len(s); i++ {
				switch s[i] {
				case '[':
					depth++
				case ']':
					depth--
					if depth == 0 {
						jsonArr := s[start : i+1]
						var tracks []trackInfo
						if err := json.Unmarshal([]byte(jsonArr), &tracks); err != nil {
							jsonArr = fixJSONKeys(jsonArr)
							_ = json.Unmarshal([]byte(jsonArr), &tracks)
						}
						if len(tracks) > 0 {
							return tracks, nil
						}
						break
					}
				}
			}
		}
	}

	// TralbumData = { ... }; extract full object
	reTralbum := regexp.MustCompile(`(?:var\s+)?TralbumData\s*=\s*(\{)`)
	if m := reTralbum.FindStringIndex(s); len(m) >= 2 {
		objStart := m[1]
		depth := 0
		for i := objStart; i < len(s); i++ {
			switch s[i] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					jsonObj := s[objStart : i+1]
					var data struct {
						TrackInfo []trackInfo `json:"trackinfo"`
					}
					if err := json.Unmarshal([]byte(jsonObj), &data); err != nil {
						jsonObj = fixJSONKeys(jsonObj)
						_ = json.Unmarshal([]byte(jsonObj), &data)
					}
					if len(data.TrackInfo) > 0 {
						return data.TrackInfo, nil
					}
					break
				}
			}
		}
	}

	return nil, fmt.Errorf("could not find trackinfo in album page")
}

func fixJSONKeys(s string) string {
	// Replace single-quoted keys with double-quoted for valid JSON
	// Match 'mp3-128': "url" or "mp3-128": "url"
	var b strings.Builder
	i := 0
	for i < len(s) {
		if i+1 < len(s) && s[i] == '\\' {
			b.WriteByte(s[i])
			b.WriteByte(s[i+1])
			i += 2
			continue
		}
		// Already "key":
		if s[i] == '"' {
			b.WriteByte(s[i])
			i++
			for i < len(s) {
				if s[i] == '\\' {
					b.WriteByte(s[i])
					if i+1 < len(s) {
						b.WriteByte(s[i+1])
						i += 2
					} else {
						i++
					}
					continue
				}
				if s[i] == '"' {
					b.WriteByte(s[i])
					i++
					break
				}
				b.WriteByte(s[i])
				i++
			}
			continue
		}
		// 'key': value -> "key": value
		if s[i] == '\'' {
			b.WriteByte('"')
			i++
			for i < len(s) && s[i] != '\'' {
				if s[i] == '\\' {
					b.WriteByte(s[i])
					i++
				}
				b.WriteByte(s[i])
				i++
			}
			if i < len(s) {
				b.WriteByte('"')
				i++
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func downloadTrack(client *http.Client, streamURL, refererOrigin, outPath string) error {
	req, err := http.NewRequest("GET", streamURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", refererOrigin+"/")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

func sanitizeDir(s string) string {
	return strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return -1
		}
		return r
	}, s), " .")
}

func sanitizeFilename(s string) string {
	return strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return -1
		}
		return r
	}, s), " .")
}
