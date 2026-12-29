package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type stored struct {
	Shows   map[string]Show
	Updated map[string]time.Time
}
type service struct {
	downloadKeys    map[string]bool
	downloadVideos  map[string]string
	downloadAliases map[string]string
	extractor       string
	youtube         youtubeClient
	file            string
	state           stored
	current         atomic.Pointer[catalog]
	mu              sync.Mutex
	misses          map[string]time.Time
}

func openService(dir, key string) (*service, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	s := &service{file: filepath.Join(dir, "matches.json"), misses: map[string]time.Time{}, youtube: youtubeClient{key, &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}}
	if e := read(s.file, &s.state); e != nil {
		return nil, e
	}
	if s.state.Shows == nil {
		s.state.Shows = map[string]Show{}
	}
	if s.state.Updated == nil {
		s.state.Updated = map[string]time.Time{}
	}
	var local []Show
	if e := read(filepath.Join(dir, "catalog.json"), &local); e != nil {
		return nil, e
	}
	for _, show := range local {
		merged, e := merge(s.state.Shows[show.ID], show)
		if e != nil {
			return nil, e
		}
		s.state.Shows[show.ID] = merged
	}
	if e := enrich(dir, s.state.Shows); e != nil {
		return nil, e
	}
	s.current.Store(build(s.state.Shows))
	return s, nil
}

var enclosed = regexp.MustCompile(`\[([a-zA-Z0-9_-]+)\]`)

func hints(q match) (title, source, id string) {
	title = q.Title
	if q.Type == 3 {
		title = q.ParentTitle
	} else if q.Type == 4 {
		title = q.GrandparentTitle
	}
	for _, m := range enclosed.FindAllStringSubmatch(q.Filename+" "+title, -1) {
		v := m[1]
		if video.MatchString(v) {
			id = v
		} else if channelID.MatchString(v) || playlistID.MatchString(v) {
			source = v
		}
		if v == id || v == source {
			title = strings.TrimSpace(strings.ReplaceAll(title, m[0], ""))
		}
	}
	if strings.HasPrefix(q.Guid, "youtube://") {
		v := strings.TrimPrefix(q.Guid, "youtube://")
		if video.MatchString(v) {
			id = v
		} else if channelID.MatchString(v) || playlistID.MatchString(v) {
			source = v
		}
	}
	return
}

var creatorFile = regexp.MustCompile(`(?i)^S[0-9]{1,4}E[0-9]{1,6} - (?:[0-9]{4}-[0-9]{2}-[0-9]{2} - )?(.+) \[([a-z0-9_-]{11})\]\.[a-z0-9]+$`)

func coords(q match, ep *Episode) {
	if m := numbered.FindStringSubmatch(filepath.Base(strings.ReplaceAll(q.Filename, "\\", "/"))); m != nil {
		ep.Season, _ = strconv.Atoi(m[1])
		ep.Index, _ = strconv.Atoi(m[2])
	}
	if q.Type == 4 && q.ParentIndex != nil && q.Index != nil {
		ep.Season = *q.ParentIndex
		ep.Index = *q.Index
	}
	if q.Type == 4 && ep.Date == "" {
		ep.Date = day(q.Date)
	}
}
func keyFor(q match, show Show, id string) string {
	switch q.Type {
	case 2:
		return "show_" + show.ID
	case 3:
		if q.Index != nil {
			return fmt.Sprintf("season_%s_%d", show.ID, *q.Index)
		}
	case 4:
		if id != "" {
			return "episode_" + show.ID + "_" + id
		}
	}
	return ""
}
func (s *service) resolve(ctx context.Context, q match) []obj {
	if q.Type < 2 || q.Type > 4 {
		return nil
	}
	title, source, id := hints(q)
	c := s.current.Load()
	if strings.HasPrefix(q.Guid, agent+"://") {
		return c.find(q)
	}
	if norm(title) == "" && id == "" && source == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c = s.current.Load()
	if source == "" && title == "" {
		source = s.downloadVideos[id]
	}
	if alias := s.downloadAliases[source]; alias != "" {
		source = alias
	}
	if source == "" {
		for k, v := range s.state.Shows {
			if norm(title) == norm(v.Title) && (q.Type != 2 || q.Year == 0 || v.Year == 0 || q.Year == v.Year) {
				if source != "" {
					if id == "" {
						return c.find(q)
					}
					return nil
				}
				source = k
			}
		}
	}
	old := s.state.Shows[source]
	key := keyFor(q, old, id)
	prior := func() []obj {
		if key != "" && c.nodes[key] != nil {
			return []obj{c.nodes[key]}
		}
		if q.Type == 4 && id == "" && old.ID != "" {
			// Limit matches to the requested series even if multiple names coincide.
			var matches []obj
			for _, v := range old.Episodes {
				if (q.Date != "" && q.Date == v.Date) || (q.Date == "" && q.ParentIndex != nil && q.Index != nil && *q.ParentIndex == v.Season && *q.Index == v.Index) {
					matches = append(matches, c.nodes["episode_"+old.ID+"_"+v.ID])
				}
			}
			if len(matches) > 1 && q.Manual != 1 {
				return nil
			}
			return matches
		}
		if id != "" || source != "" && old.ID == "" {
			return nil
		}
		return c.find(q)
	}
	mode := "public/"
	if s.youtube.key != "" {
		mode = "api/"
	}
	if s.hasExtractor() && id != "" {
		mode = "yt-dlp/" + mode
	}
	stamp := mode + source + "/" + id
	if ctx.Err() != nil {
		return prior()
	}
	// A channel listing groups uploads by year before Plex supplies its own numbering.
	if q.Type == 4 && id != "" && old.ID != "" {
		var pos Episode
		coords(q, &pos)
		if pos.Season > 0 && pos.Season < 1000 && pos.Index > 0 {
			for i, ep := range old.Episodes {
				if ep.ID != id || ep.Season < 1900 || !strings.HasPrefix(ep.Date, strconv.Itoa(ep.Season)+"-") {
					continue
				}
				updated := old
				updated.Episodes = append([]Episode(nil), old.Episodes...)
				updated.Episodes[i].Season, updated.Episodes[i].Index = pos.Season, pos.Index
				// Validate the full series before replacing the cached positions.
				if _, err := merge(Show{}, updated); err != nil {
					log.Print("plex episode position conflict")
					return nil
				}
				old = updated
				c = s.storeShow(updated)
				break
			}
		}
	}
	if s.downloadKeys[key] && c.nodes[key] != nil && (q.Type != 2 || old.Poster != "" && old.Summary != "") {
		return prior()
	}
	if old.ID != "" && time.Since(s.state.Updated[stamp]) < 24*time.Hour {
		return prior()
	}
	if id == "" && old.ID != "" && !channelID.MatchString(source) && !playlistID.MatchString(source) {
		return prior()
	}
	if id == "" && old.ID != "" && len(prior()) > 0 && q.Type != 2 {
		return prior()
	}
	if id == "" && source == "" && len(c.find(q)) > 0 {
		return c.find(q)
	}
	miss := stamp + "/" + norm(title)
	if time.Now().Before(s.misses[miss]) {
		return prior()
	}
	if len(s.misses) > 1024 {
		s.misses = map[string]time.Time{}
	}
	s.misses[miss] = time.Now().Add(5 * time.Minute)
	var show Show
	localOnly := false
	if id != "" {
		v, ok := s.extractVideo(ctx, id)
		if !ok {
			v, ok = s.youtube.videos(ctx, []string{id})[id]
		}
		var ep Episode
		if ok {
			ep = v.episode()
			if source == "" && channelID.MatchString(v.Snippet.ChannelID) {
				source = v.Snippet.ChannelID
			}
		} else {
			var author string
			ep, author = s.youtube.oembed(ctx, id)
			v.Snippet.ChannelTitle = author
		}
		if source != "" && old.ID == "" {
			old = s.state.Shows[source]
		}
		// Enrich incomplete matches without changing Plex's existing series ID.
		lookup := source
		if strings.HasPrefix(source, "yt_") && channelID.MatchString(v.Snippet.ChannelID) && norm(old.Title) == norm(v.Snippet.ChannelTitle) {
			lookup = v.Snippet.ChannelID
		}
		missing := old.Poster == "" || old.Summary == ""
		retry := ok && missing && s.youtube.key != "" && time.Since(s.state.Updated["series/"+lookup]) >= 24*time.Hour
		if source != "" && (old.ID == "" || !ok || retry) {
			if !ok {
				show = s.youtube.feed(ctx, source)
			} else {
				show = s.youtube.series(ctx, lookup, false)
				if show.Poster != "" || show.Summary != "" {
					s.state.Updated["series/"+lookup] = time.Now()
				}
			}
			for _, item := range show.Episodes {
				if item.ID == id {
					ep = item
					break
				}
			}
			// Do not associate every upload with a single playlist merely because its owner matches.
			show.Episodes = nil
		}
		if ep.ID == "" {
			// Only trust the final ID in a numbered PlayArr basename.
			m := creatorFile.FindStringSubmatch(filepath.Base(strings.ReplaceAll(q.Filename, "\\", "/")))
			if m == nil || m[2] != id || strings.TrimSpace(m[1]) == "" || (source == "" && title == "") || len(prior()) != 0 {
				return prior()
			}
			ep = Episode{ID: id, Title: strings.TrimSpace(m[1])}
			localOnly = true
		}
		if source == "" {
			source = fmt.Sprintf("yt_%x", sha256.Sum256([]byte(norm(first(title, v.Snippet.ChannelTitle, id)))))
		}
		coords(q, &ep)
		show.ID = source
		show.Title = first(old.Title, title, show.Title, v.Snippet.ChannelTitle, ep.Title)
		show.Studio = first(show.Studio, v.Snippet.ChannelTitle)
		show.Episodes = []Episode{ep}
	} else {
		if source == "" {
			if len(title) > 240 || strings.ContainsAny(title, "/\\") {
				return nil
			}
			source = s.youtube.search(ctx, title)
		}
		if source == "" {
			return prior()
		}
		old = s.state.Shows[source]
		show = s.youtube.series(ctx, source, true)
		if show.Title == "" {
			return prior()
		}
		show.Title = first(old.Title, title, show.Title)
	}
	if q.Type == 2 {
		show.Year = q.Year
	}
	next, e := merge(old, show)
	if e != nil {
		return prior()
	}
	if !localOnly {
		s.state.Updated[mode+next.ID+"/"+id] = time.Now()
	}
	c = s.storeShow(next)
	if !localOnly {
		delete(s.misses, miss)
	}
	key = keyFor(q, next, id)
	old = next
	return prior()
}
func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c := s.current.Load()
	mode := "oEmbed + RSS"
	if s.youtube.key != "" {
		mode = "YouTube Data API + oEmbed + RSS"
	}
	if s.hasExtractor() {
		mode = "yt-dlp + " + mode
	}
	switch r.URL.Path {
	case "/":
		dashboard.Execute(w, obj{"Shows": c.children[""], "Tree": c.children, "Warning": c.status, "Mode": mode})
	case "/health":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(obj{"series": len(c.children[""]), "warning": c.status, "mode": mode})
	case "/tv/library/metadata/matches", "/library/metadata/matches":
		start := time.Now()
		if r.Method != "POST" {
			log.Print("plex match rejected: expected POST")
			w.WriteHeader(405)
			return
		}
		var q match
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&q) != nil {
			log.Print("plex match rejected: invalid JSON")
			http.Error(w, "invalid match", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		_, source, videoID := hints(q)
		log.Printf("plex match type=%d filename=%t guid=%t source=%q video=%q", q.Type, q.Filename != "", q.Guid != "", source, videoID)
		rows := s.resolve(ctx, q)
		log.Printf("plex result type=%d matches=%d elapsed=%s context=%v", q.Type, len(rows), time.Since(start).Round(time.Millisecond), ctx.Err())
		s.current.Load().respond(w, rows, "Metadata", q.IncludeChildren == 1 || r.URL.Query().Get("includeChildren") == "1")
	default:
		c.ServeHTTP(w, r)
	}
}

// Caller holds s.mu.
func (s *service) storeShow(show Show) *catalog {
	s.state.Shows[show.ID] = show
	raw, e := json.Marshal(s.state)
	if e == nil {
		e = atomicFile(s.file, raw)
	}
	c := build(s.state.Shows)
	if e != nil {
		c.status = "Cannot save metadata cache"
	}
	s.current.Store(c)
	return c
}
