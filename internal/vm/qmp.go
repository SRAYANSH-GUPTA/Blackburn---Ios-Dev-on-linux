package vm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

type QMP struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
	id     uint64
}

func Connect(ctx context.Context, socket string) (*QMP, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	q := &QMP{conn: conn, reader: bufio.NewReader(conn)}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	line, err := q.reader.ReadBytes('\n')
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("QMP greeting: %w", err)
	}
	var greeting map[string]json.RawMessage
	if err = json.Unmarshal(line, &greeting); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("QMP greeting: %w", err)
	}
	if _, ok := greeting["QMP"]; !ok {
		_ = conn.Close()
		return nil, errors.New("QMP greeting missing QMP key")
	}
	if _, err = q.command("qmp_capabilities", nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return q, nil
}

func (q *QMP) command(name string, args map[string]any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return q.commandContext(ctx, name, args)
}

func (q *QMP) commandContext(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(10 * time.Second)
	}
	if err := q.conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	defer func() { _ = q.conn.SetDeadline(time.Time{}) }()
	q.id++
	request := map[string]any{"execute": name, "id": q.id}
	if len(args) > 0 {
		request["arguments"] = args
	}
	b, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	if _, err = q.conn.Write(b); err != nil {
		return nil, err
	}
	for {
		line, err := q.reader.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		var response struct {
			Return json.RawMessage `json:"return"`
			Error  *struct {
				Desc string `json:"desc"`
			} `json:"error"`
			Event string `json:"event"`
			ID    uint64 `json:"id"`
		}
		if err = json.Unmarshal(line, &response); err != nil {
			return nil, fmt.Errorf("QMP response: %w", err)
		}
		if response.Event != "" {
			continue
		}
		if response.ID != 0 && response.ID != q.id {
			continue
		}
		if response.Error != nil {
			return nil, fmt.Errorf("QMP %s: %s", name, response.Error.Desc)
		}
		return response.Return, nil
	}
}

func (q *QMP) QueryStatus() (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return q.QueryStatusContext(ctx)
}

func (q *QMP) QueryStatusContext(ctx context.Context) (map[string]any, error) {
	b, err := q.commandContext(ctx, "query-status", nil)
	if err != nil {
		return nil, err
	}
	var status map[string]any
	err = json.Unmarshal(b, &status)
	return status, err
}

func (q *QMP) Screendump(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return q.ScreendumpContext(ctx, path)
}

func (q *QMP) ScreendumpContext(ctx context.Context, path string) error {
	_, err := q.commandContext(ctx, "screendump", map[string]any{"filename": path})
	return err
}

func (q *QMP) SystemPowerdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return q.SystemPowerdownContext(ctx)
}

func (q *QMP) SystemPowerdownContext(ctx context.Context) error {
	_, err := q.commandContext(ctx, "system_powerdown", nil)
	return err
}

func (q *QMP) SendKey(keys []string, holdMS int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return q.SendKeyContext(ctx, keys, holdMS)
}

func (q *QMP) SendKeyContext(ctx context.Context, keys []string, holdMS int) error {
	qcodes := make([]map[string]string, 0, len(keys))
	for _, key := range keys {
		if key == "" {
			return errors.New("empty QMP key")
		}
		qcodes = append(qcodes, map[string]string{"type": "qcode", "data": key})
	}
	if len(qcodes) == 0 {
		return errors.New("no QMP keys")
	}
	_, err := q.commandContext(ctx, "send-key", map[string]any{"keys": qcodes, "hold-time": holdMS})
	return err
}
func (q *QMP) Close() error {
	if q == nil || q.conn == nil {
		return nil
	}
	return q.conn.Close()
}
