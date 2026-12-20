// Command sse is the part of the Lanes load test that k6 cannot do: it keeps the live event
// streams of the people open, two per person like a browser tab (the overview stream and the
// stream of the board that is open), and measures how well the server holds them.
//
// People come online and go offline along the same STAGES as the k6 scenario, person n being
// seeded person n. Every few seconds a probe posts a chat message as one connected person and
// times how long it takes to arrive on the stream of another one, which is the whole path
// from the commit through Postgres LISTEN/NOTIFY and the hub to the socket.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type person struct {
	Session string `json:"session"`
	Token   string `json:"token"`
}

type stage struct {
	length time.Duration
	users  int
}

// online is one connected person: the streams it holds and the chat channels it can write in.
type online struct {
	index    int
	cancel   context.CancelFunc
	channels []string
	arrived  chan string // ids of the chat messages that reached the overview stream
}

type holder struct {
	base    string
	people  []person
	client  *http.Client
	started time.Time

	mutex  sync.Mutex
	online map[int]*online

	streamsOpen                  atomic.Int64
	drops, connectFailures       atomic.Int64
	eventsByName                 sync.Map // name -> *atomic.Int64
	probesSent, probesLost       atomic.Int64
	openMillis, probeMillis      []float64
	openMillisLock, probeMillisL sync.Mutex
}

func main() {
	base := flag.String("base", "", "address of the server")
	usersFile := flag.String("users", "", "users.json of the seeder")
	stageList := flag.String("stages", "", "ramp as duration:users,... (the same as the k6 scenario)")
	out := flag.String("out", "", "directory for sse-samples.csv and sse-summary.json")
	flag.Parse()
	raw, err := os.ReadFile(*usersFile)
	if err != nil {
		log.Fatal(err)
	}
	var people []person
	if err := json.Unmarshal(raw, &people); err != nil {
		log.Fatal(err)
	}
	stages := parseStages(*stageList)
	var total time.Duration
	for _, s := range stages {
		total += s.length
	}
	h := &holder{
		base: *base, people: people, online: map[int]*online{}, started: time.Now(),
		client: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 64, ResponseHeaderTimeout: 30 * time.Second}},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, total+5*time.Second)
	defer cancel()

	samples, err := os.Create(filepath.Join(*out, "sse-samples.csv"))
	if err != nil {
		log.Fatal(err)
	}
	defer samples.Close()
	fmt.Fprintln(samples, "second,target_people,streams_open,drops,connect_failures,probes_sent,probes_lost,events")

	go h.probeLoop(ctx)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	lastSample := time.Now()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-tick.C:
			target := targetAt(stages, time.Since(h.started))
			h.setPeople(ctx, target)
			if time.Since(lastSample) >= 5*time.Second {
				lastSample = time.Now()
				fmt.Fprintf(samples, "%d,%d,%d,%d,%d,%d,%d,%d\n", int(time.Since(h.started).Seconds()), target, h.streamsOpen.Load(),
					h.drops.Load(), h.connectFailures.Load(), h.probesSent.Load(), h.probesLost.Load(), h.eventTotal())
			}
		}
	}
	h.setPeople(context.Background(), 0)
	h.writeSummary(filepath.Join(*out, "sse-summary.json"))
}

func parseStages(list string) []stage {
	var stages []stage
	for _, part := range strings.Split(list, ",") {
		length, users, _ := strings.Cut(part, ":")
		unit := time.Second
		if strings.HasSuffix(length, "m") {
			unit = time.Minute
		}
		count, err := strconv.Atoi(strings.TrimRight(length, "ms"))
		if err != nil {
			log.Fatalf("stage %q: %v", part, err)
		}
		target, err := strconv.Atoi(users)
		if err != nil {
			log.Fatalf("stage %q: %v", part, err)
		}
		stages = append(stages, stage{length: time.Duration(count) * unit, users: target})
	}
	return stages
}

// targetAt is the number of people online at the given time: a straight line from the end of the
// previous stage to the target of the current one, as k6's ramping-vus does.
func targetAt(stages []stage, elapsed time.Duration) int {
	from := 0
	for _, s := range stages {
		if elapsed < s.length {
			return from + int(float64(s.users-from)*float64(elapsed)/float64(s.length))
		}
		elapsed -= s.length
		from = s.users
	}
	return 0
}

// setPeople brings the people online and offline until exactly the first target are connected.
func (h *holder) setPeople(ctx context.Context, target int) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	for i := 0; i < target && i < len(h.people); i++ {
		if h.online[i] == nil {
			personCtx, cancel := context.WithCancel(ctx)
			p := &online{index: i, cancel: cancel, arrived: make(chan string, 64)}
			h.online[i] = p
			go h.run(personCtx, p)
		}
	}
	for i, p := range h.online {
		if i >= target {
			p.cancel()
			delete(h.online, i)
		}
	}
}

func (h *holder) request(ctx context.Context, method, path string, body []byte, p person) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, h.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if p.Token != "" {
		req.Header.Set("Authorization", "Bearer "+p.Token)
	} else {
		req.Header.Set("Cookie", "lanes_session="+p.Session)
		req.Header.Set("X-Requested-With", "lanes")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (h *holder) getJSON(ctx context.Context, path string, p person, into any) error {
	req, err := h.request(ctx, "GET", path, nil, p)
	if err != nil {
		return err
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

// run is one person coming online: what the app loads first, then the two streams.
func (h *holder) run(ctx context.Context, p *online) {
	who := h.people[p.index]
	var listing struct {
		Personal []struct{ ID string } `json:"personal"`
		Teams    []struct {
			Boards []struct{ ID string } `json:"boards"`
		} `json:"teams"`
		Shared []struct{ ID string } `json:"shared"`
	}
	if err := h.getJSON(ctx, "/api/boards", who, &listing); err != nil {
		h.connectFailures.Add(1)
		return
	}
	var homeBoard string
	switch {
	case len(listing.Personal) > 0:
		homeBoard = listing.Personal[0].ID
	case len(listing.Teams) > 0 && len(listing.Teams[0].Boards) > 0:
		homeBoard = listing.Teams[0].Boards[0].ID
	case len(listing.Shared) > 0:
		homeBoard = listing.Shared[0].ID
	}
	var channels []struct {
		ID       string `json:"id"`
		CanWrite bool   `json:"can_write"`
	}
	if err := h.getJSON(ctx, "/api/chat/channels", who, &channels); err == nil {
		h.mutex.Lock()
		for _, channel := range channels {
			if channel.CanWrite {
				p.channels = append(p.channels, channel.ID)
			}
		}
		h.mutex.Unlock()
	}
	if homeBoard != "" {
		go h.hold(ctx, who, "/api/me/events?board="+homeBoard, nil)
	}
	h.hold(ctx, who, "/api/me/events?overview=boards", p.arrived)
}

// hold keeps one stream open, reconnecting after a drop like EventSource does.
func (h *holder) hold(ctx context.Context, who person, path string, arrived chan<- string) {
	for ctx.Err() == nil {
		h.readStream(ctx, who, path, arrived)
		if ctx.Err() != nil {
			return
		}
		h.drops.Add(1)
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

func (h *holder) readStream(ctx context.Context, who person, path string, arrived chan<- string) {
	req, err := h.request(ctx, "GET", path, nil, who)
	if err != nil {
		return
	}
	asked := time.Now()
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			h.connectFailures.Add(1)
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.connectFailures.Add(1)
		io.Copy(io.Discard, resp.Body)
		return
	}
	h.streamsOpen.Add(1)
	defer h.streamsOpen.Add(-1)
	reader := bufio.NewReader(resp.Body)
	opened := false
	name := ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, ": connected") && !opened:
			opened = true
			h.record(&h.openMillisLock, &h.openMillis, time.Since(asked))
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			h.countEvent(name)
			if name == "chat" && arrived != nil {
				var chat struct {
					MessageID string `json:"message_id"`
				}
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &chat) == nil && chat.MessageID != "" {
					select {
					case arrived <- chat.MessageID:
					default:
					}
				}
			}
		}
	}
}

func (h *holder) record(lock *sync.Mutex, into *[]float64, d time.Duration) {
	lock.Lock()
	defer lock.Unlock()
	*into = append(*into, float64(d.Microseconds())/1000)
}

func (h *holder) countEvent(name string) {
	counter, _ := h.eventsByName.LoadOrStore(name, new(atomic.Int64))
	counter.(*atomic.Int64).Add(1)
}

func (h *holder) eventTotal() int64 {
	var total int64
	h.eventsByName.Range(func(_, counter any) bool {
		total += counter.(*atomic.Int64).Load()
		return true
	})
	return total
}

// probeLoop posts a chat message as one person and waits for it on the stream of another one in
// the same channel.
func (h *holder) probeLoop(ctx context.Context) {
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		sender, receiver, channel := h.pickPair()
		if sender == nil {
			continue
		}
		h.probe(ctx, sender, receiver, channel)
	}
}

func (h *holder) pickPair() (sender, receiver *online, channel string) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	byChannel := map[string][]*online{}
	for _, p := range h.online {
		for _, c := range p.channels {
			byChannel[c] = append(byChannel[c], p)
		}
	}
	var candidates []string
	for c, members := range byChannel {
		if len(members) >= 2 {
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		return nil, nil, ""
	}
	sort.Strings(candidates)
	channel = candidates[int(time.Since(h.started).Seconds())%len(candidates)]
	members := byChannel[channel]
	sort.Slice(members, func(a, b int) bool { return members[a].index < members[b].index })
	return members[0], members[len(members)-1], channel
}

func (h *holder) probe(ctx context.Context, sender, receiver *online, channel string) {
	h.probesSent.Add(1)
	// Ids of earlier messages that nobody read must not fill the channel and drop this probe's.
	for drained := false; !drained; {
		select {
		case <-receiver.arrived:
		default:
			drained = true
		}
	}
	body, _ := json.Marshal(map[string]string{"body": "probe"})
	req, err := h.request(ctx, "POST", "/api/chat/channels/"+channel+"/messages", body, h.people[sender.index])
	if err != nil {
		return
	}
	posted := time.Now()
	resp, err := h.client.Do(req)
	if err != nil {
		h.probesLost.Add(1)
		return
	}
	var message struct {
		ID string `json:"id"`
	}
	json.NewDecoder(resp.Body).Decode(&message)
	resp.Body.Close()
	if resp.StatusCode >= 300 || message.ID == "" {
		h.probesLost.Add(1)
		return
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case id := <-receiver.arrived:
			if id == message.ID {
				h.record(&h.probeMillisL, &h.probeMillis, time.Since(posted))
				return
			}
		case <-deadline:
			h.probesLost.Add(1)
			return
		case <-ctx.Done():
			return
		}
	}
}

func percentiles(values []float64) map[string]float64 {
	if len(values) == 0 {
		return map[string]float64{}
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	at := func(q float64) float64 { return sorted[int(q*float64(len(sorted)-1))] }
	return map[string]float64{"count": float64(len(sorted)), "p50": at(0.5), "p95": at(0.95), "p99": at(0.99), "max": sorted[len(sorted)-1]}
}

func (h *holder) writeSummary(path string) {
	events := map[string]int64{}
	h.eventsByName.Range(func(name, counter any) bool {
		events[name.(string)] = counter.(*atomic.Int64).Load()
		return true
	})
	summary := map[string]any{
		"stream_open_ms": percentiles(h.openMillis),
		"chat_event_ms":  percentiles(h.probeMillis),
		"probes_sent":    h.probesSent.Load(),
		"probes_lost":    h.probesLost.Load(),
		"drops":          h.drops.Load(),
		"connect_fails":  h.connectFailures.Load(),
		"events":         events,
	}
	raw, _ := json.MarshalIndent(summary, "", " ")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		log.Fatal(err)
	}
}
