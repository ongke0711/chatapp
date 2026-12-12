package hub_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"chatapp/server/internal/hub"
	"chatapp/shared/protocol"

	"github.com/coder/websocket"
)

const wait = 5 * time.Second

type testHub struct {
	t   *testing.T
	h   *hub.Hub
	srv *httptest.Server

	mu   sync.Mutex
	got  []protocol.Envelope // gói tin onMessage nhận được
	from []int64
}

// newHub chạy hub sau một httptest server; user id lấy từ ?user=.
// onMessage trả lời bằng sự kiện "echo" mang lại Data của gói tin.
func newHub(t *testing.T, setup func(*hub.Hub)) *testHub {
	t.Helper()
	th := &testHub{t: t, h: hub.New()}
	if setup != nil {
		setup(th.h)
	}
	th.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, _ := strconv.ParseInt(r.URL.Query().Get("user"), 10, 64)
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		th.h.Serve(r.Context(), ws, uid, func(ctx context.Context, c *hub.Conn, env protocol.Envelope) {
			th.mu.Lock()
			th.got = append(th.got, env)
			th.from = append(th.from, c.UserID)
			th.mu.Unlock()
			c.SendSelf("echo", env.Data)
		})
	}))
	t.Cleanup(th.srv.Close)
	return th
}

type client struct {
	t      *testing.T
	ws     *websocket.Conn
	events chan protocol.Envelope
	done   chan struct{}
	err    error // lỗi đọc cuối cùng, đọc sau khi done đóng
}

// dial mở kết nối; read=false thì không đọc (và vì thế không trả lời ping).
func (th *testHub) dial(user int64, read bool) *client {
	th.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	url := "ws" + strings.TrimPrefix(th.srv.URL, "http") + "/?user=" + strconv.FormatInt(user, 10)
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		th.t.Fatal(err)
	}
	c := &client{t: th.t, ws: ws, events: make(chan protocol.Envelope, 100), done: make(chan struct{})}
	th.t.Cleanup(func() { ws.CloseNow() })
	if read {
		go func() {
			defer close(c.done)
			for {
				_, b, err := ws.Read(context.Background())
				if err != nil {
					c.err = err
					return
				}
				var env protocol.Envelope
				if err := json.Unmarshal(b, &env); err != nil {
					c.err = err
					return
				}
				c.events <- env
			}
		}()
	}
	return c
}

// next trả về sự kiện kế tiếp có kiểu typ (bỏ qua các kiểu khác).
func (c *client) next(typ string) protocol.Envelope {
	c.t.Helper()
	timeout := time.After(wait)
	for {
		select {
		case env := <-c.events:
			if env.Type == typ {
				return env
			}
		case <-timeout:
			c.t.Fatalf("không nhận được sự kiện %q", typ)
		}
	}
}

func (c *client) presence() protocol.Presence {
	c.t.Helper()
	var p protocol.Presence
	if err := json.Unmarshal(c.next(protocol.EvPresence).Data, &p); err != nil {
		c.t.Fatal(err)
	}
	return p
}

func (c *client) send(typ string, v any) {
	c.t.Helper()
	env, _ := protocol.NewEnvelope(typ, v)
	b, _ := json.Marshal(env)
	if err := c.ws.Write(context.Background(), websocket.MessageText, b); err != nil {
		c.t.Fatal(err)
	}
}

// ready chờ tới khi server đã đăng ký kết nối (vòng đọc chỉ chạy sau khi add).
func (c *client) ready() {
	c.t.Helper()
	c.send("ping", "ready")
	c.next("echo")
}

// closed chờ kết nối bị server đóng và trả về mã đóng.
func (c *client) closed() websocket.StatusCode {
	c.t.Helper()
	select {
	case <-c.done:
		return websocket.CloseStatus(c.err)
	case <-time.After(wait):
		c.t.Fatal("kết nối không bị đóng")
		return 0
	}
}

func (c *client) quiet(d time.Duration) {
	c.t.Helper()
	select {
	case env := <-c.events:
		c.t.Fatalf("nhận sự kiện ngoài ý muốn: %s %s", env.Type, env.Data)
	case <-c.done:
		c.t.Fatalf("kết nối bị đóng: %v", c.err)
	case <-time.After(d):
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("hết thời gian chờ: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPresence(t *testing.T) {
	th := newHub(t, nil)
	a := th.dial(1, true)
	if p := a.presence(); p != (protocol.Presence{UserID: 1, Online: true}) {
		t.Fatalf("A thấy %+v", p)
	}
	b1 := th.dial(2, true)
	if p := a.presence(); p != (protocol.Presence{UserID: 2, Online: true}) {
		t.Fatalf("A thấy %+v khi B kết nối", p)
	}
	// Kết nối thứ hai của B: không phát online lần nữa.
	b2 := th.dial(2, true)
	b2.ready()
	if on := th.h.OnlineUsers(); !on[1] || !on[2] || len(on) != 2 {
		t.Errorf("OnlineUsers = %v", on)
	}
	// Đóng một kết nối của B: B vẫn online.
	b1.ws.Close(websocket.StatusNormalClosure, "")
	b2.ready()
	time.Sleep(50 * time.Millisecond)
	if !th.h.OnlineUsers()[2] {
		t.Error("B offline dù còn một kết nối")
	}
	// Đóng kết nối cuối: A thấy B offline, và đây là sự kiện presence kế tiếp
	// (không có online thừa từ kết nối thứ hai).
	b2.ws.Close(websocket.StatusNormalClosure, "")
	if p := a.presence(); p != (protocol.Presence{UserID: 2, Online: false}) {
		t.Fatalf("A thấy %+v, muốn B offline", p)
	}
	eventually(t, "B rời OnlineUsers", func() bool { return !th.h.OnlineUsers()[2] })
}

func TestSendToAndBroadcast(t *testing.T) {
	th := newHub(t, nil)
	a1, a2, b, c := th.dial(1, true), th.dial(1, true), th.dial(2, true), th.dial(3, true)
	for _, x := range []*client{a1, a2, b, c} {
		x.ready()
	}

	th.h.SendTo([]int64{1, 2, 99}, "note", "riêng")
	for name, x := range map[string]*client{"a1": a1, "a2": a2, "b": b} {
		if env := x.next("note"); string(env.Data) != `"riêng"` {
			t.Errorf("%s nhận %s", name, env.Data)
		}
	}

	th.h.Broadcast("all", 42)
	for _, x := range []*client{a1, a2, b} {
		if env := x.next("all"); string(env.Data) != "42" {
			t.Errorf("Broadcast data = %s", env.Data)
		}
	}
	// c không thuộc SendTo: ngoài presence, sự kiện kế tiếp của c phải là "all".
	for env := c.next("all"); ; env = c.next("all") {
		if string(env.Data) == "42" {
			break
		}
	}
	select {
	case env := <-c.events:
		if env.Type == "note" {
			t.Error("c nhận sự kiện SendTo không dành cho mình")
		}
	default:
	}
	c2 := th.dial(3, true)
	c2.ready()
	th.h.SendTo([]int64{3}, "chi-c", nil)
	c.next("chi-c")
	c2.next("chi-c")
	// Giá trị không marshal được thì bỏ qua, không panic.
	th.h.Broadcast("bad", make(chan int))
	th.h.SendTo([]int64{1}, "bad", make(chan int))
}

func TestOnMessage(t *testing.T) {
	th := newHub(t, nil)
	a := th.dial(7, true)
	a.next(protocol.EvPresence)

	if err := a.ws.Write(context.Background(), websocket.MessageText, []byte("{không phải json")); err != nil {
		t.Fatal(err)
	}
	var e protocol.ErrorEvent
	if err := json.Unmarshal(a.next(protocol.EvError).Data, &e); err != nil || e.Message == "" {
		t.Errorf("sự kiện lỗi = %+v, %v", e, err)
	}
	// Gói tin lỗi không làm đóng kết nối; các gói sau được xử lý theo thứ tự.
	for i := range 5 {
		a.send(protocol.EvMessageSend, protocol.SendMessage{ChannelID: int64(i), Text: "t"})
	}
	for i := range 5 {
		var m protocol.SendMessage
		json.Unmarshal(a.next("echo").Data, &m)
		if m.ChannelID != int64(i) {
			t.Fatalf("echo %d có ChannelID %d (sai thứ tự)", i, m.ChannelID)
		}
	}
	th.mu.Lock()
	defer th.mu.Unlock()
	if len(th.got) != 5 || th.got[0].Type != protocol.EvMessageSend || th.from[0] != 7 {
		t.Errorf("onMessage nhận %d gói, gói đầu %+v từ %d", len(th.got), th.got[0], th.from[0])
	}
}

func TestDisconnect(t *testing.T) {
	th := newHub(t, nil)
	a1, a2, b := th.dial(1, true), th.dial(1, true), th.dial(2, true)
	for _, x := range []*client{a1, a2, b} {
		x.ready()
	}
	th.h.Disconnect(1, "bị vô hiệu hoá")
	for _, x := range []*client{a1, a2} {
		if code := x.closed(); code != websocket.StatusPolicyViolation {
			t.Errorf("mã đóng = %v", code)
		}
	}
	if p := b.presence(); p != (protocol.Presence{UserID: 1, Online: false}) {
		t.Errorf("B thấy %+v", p)
	}
	b.ready() // B vẫn kết nối
	th.h.Disconnect(99, "không có ai")

	th.h.DisconnectAll("phục hồi dữ liệu")
	if code := b.closed(); code != websocket.StatusServiceRestart {
		t.Errorf("DisconnectAll mã đóng = %v", code)
	}
	eventually(t, "không còn ai online", func() bool { return len(th.h.OnlineUsers()) == 0 })
}

// Client không trả lời ping bị đóng sau maxMissed lần; client đang đọc thì không.
func TestKeepalive(t *testing.T) {
	th := newHub(t, func(h *hub.Hub) { h.SetKeepalive(20*time.Millisecond, 100*time.Millisecond, 2) })
	alive := th.dial(1, true)
	alive.ready()
	th.dial(2, false) // không đọc => không gửi pong
	eventually(t, "kết nối im lặng bị đóng", func() bool { return !th.h.OnlineUsers()[2] })
	if p := alive.presence(); p.UserID != 2 || p.Online {
		// presence của user 2: online rồi offline; bỏ qua online.
		if p = alive.presence(); p != (protocol.Presence{UserID: 2, Online: false}) {
			t.Errorf("thấy %+v", p)
		}
	}
	alive.quiet(300 * time.Millisecond) // ~15 chu kỳ ping vẫn sống
	if !th.h.OnlineUsers()[1] {
		t.Error("client đang đọc bị đóng")
	}
}
