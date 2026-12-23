package mcpserver

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rthaines211/gutter-server/server"
)

// openQueues connects to a tool server for f. on turns the switch on or off.
func openQueues(t *testing.T, f *fake) (cs *mcp.ClientSession, on func(bool)) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "allow-queues")
	on = func(v bool) {
		var err error
		if v {
			err = os.WriteFile(file, nil, 0o600)
		} else {
			err = os.Remove(file)
		}
		if err != nil {
			t.Error(err)
		}
	}
	return connect(t, NewServer(Config{URL: f.srv.URL, Password: pw, Dir: dir}, f.library())), on
}

func addArgs(id, name, queue string) map[string]any {
	return map[string]any{"series_id": id, "series_name": name, "queue": queue}
}

func wantRefused(t *testing.T, cs *mcp.ClientSession, args map[string]any, want string) {
	t.Helper()
	if text, isErr := callRaw(t, cs, "add_to_queue", args); !isErr || text != want {
		t.Errorf("%v: %v %q, want %q", args, isErr, text, want)
	}
}

func (f *fake) puts() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if strings.HasPrefix(r, "PUT") {
			n++
		}
	}
	return n
}

func abc(t *testing.T) *fake {
	var s shelf
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		s.add(id, strings.ToUpper(id), 1)
	}
	s.finish("a", 1, 1, daysAgo(1))
	return s.serve(t)
}

func TestReadingQueues(t *testing.T) {
	f := abc(t)
	f.queues = []server.QueueResponse{{ID: "q1", Name: "One", SeriesIDs: []string{"b", "gone", "a"}}, {ID: "q2", Name: "Empty"}}
	cs, _ := openQueues(t, f)
	got := call[queuesOut](t, cs, "reading_queues", nil)
	want := []queueInfo{{"One", []queueSeries{{"b", "B", "unread"}, {"a", "A", "finished"}}}, {"Empty", nil}}
	if !reflect.DeepEqual(got.Queues, want) {
		t.Errorf("got %+v", got.Queues)
	}
}

func TestAddNeedsTheSwitch(t *testing.T) {
	f := abc(t)
	noDir := connect(t, NewServer(Config{URL: f.srv.URL, Password: pw}, f.library()))
	wantRefused(t, noDir, addArgs("a", "A", ""), msgQueuesOff)
	cs, on := openQueues(t, f)
	wantRefused(t, cs, addArgs("a", "A", ""), msgQueuesOff)
	on(true)
	call[addOut](t, cs, "add_to_queue", addArgs("a", "A", ""))
	on(false)
	wantRefused(t, cs, addArgs("b", "B", ""), msgQueuesOff)
	if n := f.puts(); n != 1 {
		t.Errorf("%d writes", n)
	}
}

func TestAddKeepsTheQueue(t *testing.T) {
	f := abc(t)
	other := server.QueueResponse{ID: "q0", Name: "Other", SeriesIDs: []string{"d"}}
	q := server.QueueResponse{ID: "q1", Name: "Weekend", Icon: "star", Color: "#112233", Position: 3, SeriesIDs: []string{"b", "gone", "a"}}
	f.queues = []server.QueueResponse{other, q}
	cs, on := openQueues(t, f)
	on(true)
	got := call[addOut](t, cs, "add_to_queue", addArgs("c", "C", " weekend "))
	if got != (addOut{Series: "C", Queue: "Weekend", Position: 4}) {
		t.Errorf("answer %+v", got)
	}
	q.SeriesIDs = []string{"b", "gone", "a", "c"}
	if !reflect.DeepEqual(f.queues, []server.QueueResponse{other, q}) {
		t.Errorf("queues %+v", f.queues)
	}
}

func TestAddMakesFromClaude(t *testing.T) {
	f := abc(t)
	f.queues = []server.QueueResponse{{ID: "q1", Name: "One"}, {ID: "q2", Name: "Two", Position: 5}}
	cs, on := openQueues(t, f)
	on(true)
	call[addOut](t, cs, "add_to_queue", addArgs("a", "A", ""))
	call[addOut](t, cs, "add_to_queue", addArgs("b", "B", "from claude"))
	if len(f.queues) != 3 {
		t.Fatalf("queues %+v", f.queues)
	}
	q := f.queues[2]
	if q.Name != "From Claude" || q.Position != 6 || !strings.HasPrefix(q.ID, "q_claude_") || !reflect.DeepEqual(q.SeriesIDs, []string{"a", "b"}) {
		t.Errorf("queue %+v", q)
	}
}

func TestAddAfterRename(t *testing.T) {
	f := abc(t)
	cs, on := openQueues(t, f)
	on(true)
	call[addOut](t, cs, "add_to_queue", addArgs("a", "A", ""))
	f.queues[0].Name = "Weekend"
	call[addOut](t, cs, "add_to_queue", addArgs("b", "B", ""))
	if len(f.queues) != 2 || f.queues[0].Name != "Weekend" || !reflect.DeepEqual(f.queues[0].SeriesIDs, []string{"a"}) ||
		f.queues[1].Name != "From Claude" || !reflect.DeepEqual(f.queues[1].SeriesIDs, []string{"b"}) {
		t.Errorf("queues %+v", f.queues)
	}
}

func TestAddChecksTheName(t *testing.T) {
	var s shelf
	s.add("b16", "Batman", 1).Year = 2016
	s.add("b40", "Batman", 1).Year = 1940
	s.add("x", "X-Men (1991)", 1).Year = 1991
	f := s.serve(t)
	cs, on := openQueues(t, f)
	on(true)
	for _, name := range []string{"Batman", "Batman (1940)", "Saga", ""} {
		wantRefused(t, cs, addArgs("b16", name, ""), "That id is Batman (2016). Nothing was added.")
	}
	if n := f.puts(); n != 0 {
		t.Errorf("%d writes", n)
	}
	if got := call[addOut](t, cs, "add_to_queue", addArgs("b16", "batman (2016) ", "")); got.Series != "Batman (2016)" {
		t.Errorf("answer %+v", got)
	}
	call[addOut](t, cs, "add_to_queue", addArgs("x", "X-Men (1991)", ""))
}

func TestAddRefusals(t *testing.T) {
	f := abc(t)
	cs, on := openQueues(t, f)
	on(true)
	wantRefused(t, cs, addArgs("nope", "Nope", ""), "No series with that id. Use an id from find_series.")
	wantRefused(t, cs, addArgs("a", "A", "Weekend"), `No queue named "Weekend". You have no queues. Nothing was added.`)
	f.queues = []server.QueueResponse{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}, {ID: "3", Name: "two"}}
	wantRefused(t, cs, addArgs("a", "A", "Weekend"), `No queue named "Weekend". Your queues: One, Two, two. Nothing was added.`)
	wantRefused(t, cs, addArgs("a", "A", "Two"), `You have more than one queue named "Two". Rename one in the app first. Nothing was added.`)
	if n := f.puts(); n != 0 {
		t.Errorf("%d writes", n)
	}
}

func TestAddTwice(t *testing.T) {
	f := abc(t)
	cs, on := openQueues(t, f)
	on(true)
	call[addOut](t, cs, "add_to_queue", addArgs("a", "A", ""))
	got := call[addOut](t, cs, "add_to_queue", addArgs("a", "A", ""))
	if got != (addOut{Series: "A", Queue: "From Claude", AlreadyThere: true, Position: 1}) || f.puts() != 1 {
		t.Errorf("answer %+v, %d writes", got, f.puts())
	}
}

func TestAddAtOnce(t *testing.T) {
	f := abc(t)
	cs, on := openQueues(t, f)
	on(true)
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		wg.Go(func() {
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "add_to_queue", Arguments: addArgs(id, id, "")})
			if err != nil || res.IsError {
				t.Errorf("%s: %+v %v", id, res, err)
			}
		})
	}
	wg.Wait()
	if len(f.queues) != 1 || len(f.queues[0].SeriesIDs) != 5 {
		t.Errorf("queues %+v", f.queues)
	}
}

func TestSwitchOffDuringSync(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	f := newFake(t, func(int, string) (int, string) {
		close(started)
		<-release
		return 200, body(1000, ser("a", "A", "a-1"), `"a"`, "", "")
	})
	cs, on := openQueues(t, f)
	on(true)
	go func() {
		<-started
		on(false)
		close(release)
	}()
	wantRefused(t, cs, addArgs("a", "A", ""), msgQueuesOff)
	if n := f.puts(); n != 0 {
		t.Errorf("%d writes", n)
	}
}

func TestAddUnsure(t *testing.T) {
	f := abc(t)
	f.onPut = func(http.ResponseWriter, *http.Request) {} // says OK, keeps nothing
	cs, on := openQueues(t, f)
	on(true)
	wantRefused(t, cs, addArgs("a", "A", ""), msgUnsure)
	// The write worked, but reading it back doesn't.
	f.onPut = func(http.ResponseWriter, *http.Request) { f.srv.Listener.Close() }
	if text, isErr := callRaw(t, cs, "add_to_queue", addArgs("a", "A", "")); !isErr || text != msgUnsure {
		t.Errorf("%v %q", isErr, text)
	}
}
