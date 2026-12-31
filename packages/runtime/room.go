package runtime

import (
	"context"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
)

var wsUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type RoomHub struct {
	rdb   *redis.Client
	mu    sync.RWMutex
	rooms map[string]map[*websocket.Conn]bool
}

func NewRoomHub(rdb *redis.Client) *RoomHub {
	return &RoomHub{
		rdb:   rdb,
		rooms: make(map[string]map[*websocket.Conn]bool),
	}
}

func (h *RoomHub) ServeWS(w http.ResponseWriter, r *http.Request, roomID string) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	h.mu.Lock()
	if h.rooms[roomID] == nil {
		h.rooms[roomID] = make(map[*websocket.Conn]bool)
	}
	h.rooms[roomID][conn] = true
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.rooms[roomID], conn)
		h.mu.Unlock()
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	channel := "gonext:room:" + roomID
	pubsub := h.rdb.Subscribe(ctx, channel)
	defer pubsub.Close()

	go func() {
		for msg := range pubsub.Channel() {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(msg.Payload))
		}
	}()

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			break
		}
		_ = h.rdb.Publish(ctx, channel, string(payload)).Err()
	}
}
