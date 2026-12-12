// Вспомогательный in-memory fake Redis сервер для изолированных тестов пакета routes.
// Реализует подмножество протокола Redis RESP2 (SELECT, AUTH, PING, GET, SET с EX/PX, INCR, DECR, TTL)
// поверх локального TCP-сокета (127.0.0.1:0), чтобы тесты запускались быстро, детерминированно
// и без внешнего контейнера Redis или сторонних зависимостей.
package routes

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type redisEntry struct {
	val       string
	expiresAt time.Time // нулевое значение означает отсутствие TTL
}

type fakeRedis struct {
	ln        net.Listener
	mu        sync.Mutex
	dbs       map[int]map[string]redisEntry
	failSetDB int // если >= 0, команда SET в этой БД вернёт ошибку Redis
}

func startFakeRedis(t *testing.T) *fakeRedis {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("startFakeRedis listen: %v", err)
	}

	s := &fakeRedis{
		ln:        ln,
		dbs:       make(map[int]map[string]redisEntry),
		failSetDB: -1,
	}

	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeRedis) addr() string {
	return s.ln.Addr().String()
}

func (s *fakeRedis) set(db int, key, val string, ttl time.Duration) {
	s.setEntry(db, key, val, ttl, false)
}

func (s *fakeRedis) setEntry(db int, key, val string, ttl time.Duration, onlyIfAbsent bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dbs[db] == nil {
		s.dbs[db] = make(map[string]redisEntry)
	}
	if existing, found := s.dbs[db][key]; onlyIfAbsent && found &&
		(existing.expiresAt.IsZero() || time.Now().Before(existing.expiresAt)) {
		return false
	}
	e := redisEntry{val: val}
	if ttl > 0 {
		e.expiresAt = time.Now().Add(ttl)
	}
	s.dbs[db][key] = e
	return true
}

func (s *fakeRedis) get(db int, key string) (redisEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	store := s.dbs[db]
	if store == nil {
		return redisEntry{}, false
	}
	e, ok := store[key]
	if !ok {
		return redisEntry{}, false
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(store, key)
		return redisEntry{}, false
	}
	return e, true
}

func (s *fakeRedis) setFailOnSet(db int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failSetDB = db
}

func (s *fakeRedis) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *fakeRedis) handleConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	curDB := 0

	for {
		args, err := readRESPCommand(r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}

		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "PING":
			_, _ = w.WriteString("+PONG\r\n")
		case "AUTH":
			_, _ = w.WriteString("+OK\r\n")
		case "SELECT":
			if len(args) < 2 {
				_, _ = w.WriteString("-ERR wrong number of arguments\r\n")
				break
			}
			db, convErr := strconv.Atoi(args[1])
			if convErr != nil {
				_, _ = w.WriteString("-ERR invalid DB index\r\n")
				break
			}
			curDB = db
			_, _ = w.WriteString("+OK\r\n")
		case "GET":
			if len(args) < 2 {
				_, _ = w.WriteString("-ERR wrong number of arguments\r\n")
				break
			}
			e, ok := s.get(curDB, args[1])
			if !ok {
				_, _ = w.WriteString("$-1\r\n")
			} else {
				_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(e.val), e.val)
			}
		case "SET":
			if len(args) < 3 {
				_, _ = w.WriteString("-ERR wrong number of arguments\r\n")
				break
			}
			s.mu.Lock()
			shouldFail := s.failSetDB == curDB
			s.mu.Unlock()
			if shouldFail {
				_, _ = w.WriteString("-ERR forced set failure\r\n")
				break
			}
			var ttl time.Duration
			onlyIfAbsent := false
			for i := 3; i < len(args); i++ {
				option := strings.ToUpper(args[i])
				switch option {
				case "NX":
					onlyIfAbsent = true
				case "EX", "PX":
					if i+1 == len(args) {
						continue
					}
					i++
					n, _ := strconv.ParseInt(args[i], 10, 64)
					ttl = time.Duration(n) * time.Millisecond
					if option == "EX" {
						ttl = time.Duration(n) * time.Second
					}
				}
			}
			if s.setEntry(curDB, args[1], args[2], ttl, onlyIfAbsent) {
				_, _ = w.WriteString("+OK\r\n")
			} else {
				_, _ = w.WriteString("$-1\r\n")
			}
		case "INCR", "DECR":
			if len(args) < 2 {
				_, _ = w.WriteString("-ERR wrong number of arguments\r\n")
				break
			}
			delta := int64(1)
			if cmd == "DECR" {
				delta = -1
			}
			val, err := s.incrBy(curDB, args[1], delta)
			if err != nil {
				_, _ = w.WriteString("-ERR value is not an integer\r\n")
			} else {
				_, _ = fmt.Fprintf(w, ":%d\r\n", val)
			}
		case "TTL":
			if len(args) < 2 {
				_, _ = w.WriteString("-ERR wrong number of arguments\r\n")
				break
			}
			e, ok := s.get(curDB, args[1])
			if !ok {
				_, _ = w.WriteString(":-2\r\n")
			} else if e.expiresAt.IsZero() {
				_, _ = w.WriteString(":-1\r\n")
			} else {
				secs := int64(time.Until(e.expiresAt) / time.Second)
				if secs < 0 {
					secs = 0
				}
				_, _ = fmt.Fprintf(w, ":%d\r\n", secs)
			}
		default:
			_, _ = fmt.Fprintf(w, "-ERR unknown command %q\r\n", cmd)
		}

		if err := w.Flush(); err != nil {
			return
		}
	}
}

func (s *fakeRedis) incrBy(db int, key string, delta int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dbs[db] == nil {
		s.dbs[db] = make(map[string]redisEntry)
	}
	e, ok := s.dbs[db][key]
	if ok && !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		ok = false
	}
	var cur int64
	if ok {
		parsed, err := strconv.ParseInt(e.val, 10, 64)
		if err != nil {
			return 0, err
		}
		cur = parsed
	}
	cur += delta
	e.val = strconv.FormatInt(cur, 10)
	s.dbs[db][key] = e
	return cur, nil
}

func readRESPCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	count, err := strconv.Atoi(line[1:])
	if err != nil || count < 0 {
		return nil, fmt.Errorf("invalid array length: %q", line)
	}
	args := make([]string, 0, count)
	for range count {
		lenLine, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		lenLine = strings.TrimRight(lenLine, "\r\n")
		if !strings.HasPrefix(lenLine, "$") {
			return nil, fmt.Errorf("expected bulk string, got %q", lenLine)
		}
		n, err := strconv.Atoi(lenLine[1:])
		if err != nil || n < 0 {
			return nil, fmt.Errorf("invalid bulk length: %q", lenLine)
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:n]))
	}
	return args, nil
}

// closedAddr возвращает локальный адрес, на котором никто не слушает (для имитации недоступности Redis).
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("closedAddr listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}
