// Package nativedx provides guest-backed native editor and preview transports.
package nativedx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"blackburn/internal/config"
)

func RemoteWorkspacePath(localDir, remoteHome string) (string, error) {
	root := localDir
	found := false
	for _, marker := range []string{"project.yml", "Config", "Resources"} {
		if _, err := os.Stat(filepath.Join(root, marker)); err == nil {
			found = true
			break
		}
	}
	if !found {
		if st, err := os.Stat(filepath.Join(root, "ios")); err == nil && st.IsDir() {
			root = filepath.Join(root, "ios")
		}
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(abs))
	return path.Join(remoteHome, ".blackburn/workspaces", hex.EncodeToString(sum[:8])), nil
}

func GenerateBuildServerJSON(dir, guestWorkspace, scheme string) (string, error) {
	b, err := json.MarshalIndent(map[string]any{
		"name": "blackburn-xcode-bsp", "version": "1", "bspVersion": "2.0",
		"languages":          []string{"swift", "objective-c", "objective-cpp", "c", "cpp"},
		"argv":               []string{"blackburn", "lsp", "--dir", dir},
		"blackburnWorkspace": guestWorkspace, "scheme": scheme,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, "buildServer.json")
	return file, config.Atomic(file, append(b, '\n'))
}

const maxBody = 16 * 1024 * 1024
const maxHeaderLine = 8 * 1024

func ReadFrame(r *bufio.Reader) ([]byte, error) {
	length := -1
	for headers := 0; ; headers++ {
		if headers > 128 {
			return nil, fmt.Errorf("too many frame headers")
		}
		var line []byte
		for {
			part, err := r.ReadSlice('\n')
			line = append(line, part...)
			if len(line) > maxHeaderLine {
				return nil, fmt.Errorf("frame header exceeds 8 KiB")
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if err != nil {
				if errors.Is(err, io.EOF) && (len(line) != 0 || headers != 0) {
					err = io.ErrUnexpectedEOF
				}
				return nil, err
			}
			break
		}
		if !bytes.HasSuffix(line, []byte("\r\n")) {
			return nil, fmt.Errorf("frame header requires CRLF")
		}
		line = line[:len(line)-2]
		if len(line) == 0 {
			break
		}
		key, value, ok := strings.Cut(string(line), ":")
		if !ok || strings.TrimSpace(key) != key || key == "" {
			return nil, fmt.Errorf("invalid frame header")
		}
		if strings.EqualFold(key, "Content-Length") {
			value = strings.TrimSpace(value)
			if length >= 0 || value == "" || strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
				return nil, fmt.Errorf("invalid Content-Length")
			}
			n, err := strconv.Atoi(value)
			if err != nil || n > maxBody {
				return nil, fmt.Errorf("frame body exceeds 16 MiB")
			}
			length = n
		}
	}
	if length < 0 {
		return nil, fmt.Errorf("missing Content-Length")
	}
	body := make([]byte, length)
	_, err := io.ReadFull(r, body)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return body, err
}

func WriteFrame(w io.Writer, payload []byte) error {
	if len(payload) > maxBody {
		return fmt.Errorf("frame body exceeds 16 MiB")
	}
	frame := append([]byte(fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))), payload...)
	for len(frame) > 0 {
		n, err := w.Write(frame)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(frame) {
			return io.ErrShortWrite
		}
		frame = frame[n:]
	}
	return nil
}

func replaceRoot(value, src, dst string) string {
	src, dst = path.Clean(src), path.Clean(dst)
	if value == src {
		return dst
	}
	prefix := strings.TrimSuffix(src, "/") + "/"
	if strings.HasPrefix(value, prefix) {
		return strings.TrimSuffix(dst, "/") + "/" + strings.TrimPrefix(value, prefix)
	}
	return value
}

func rewriteJSON(payload []byte, replace func(string) string) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("trailing JSON content")
	}
	var walk func(any) (any, error)
	walk = func(v any) (any, error) {
		switch v := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, child := range v {
				key := replace(k)
				if _, exists := out[key]; exists {
					return nil, fmt.Errorf("rewritten JSON key collision: %s", key)
				}
				next, err := walk(child)
				if err != nil {
					return nil, err
				}
				out[key] = next
			}
			return out, nil
		case []any:
			for i, child := range v {
				next, err := walk(child)
				if err != nil {
					return nil, err
				}
				v[i] = next
			}
		case string:
			return replace(v), nil
		}
		return v, nil
	}
	value, err := walk(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func RewriteLSPURIs(payload []byte, localRoot, remoteRoot string, toRemote bool) ([]byte, error) {
	src, dst := localRoot, remoteRoot
	if !toRemote {
		src, dst = dst, src
	}
	return rewriteJSON(payload, func(s string) string {
		if !strings.HasPrefix(s, "file://") {
			return s
		}
		// Decode the entire path as some clients escape slashes as well as spaces.
		p, err := url.PathUnescape(strings.TrimPrefix(s, "file://"))
		if err != nil || !strings.HasPrefix(p, "/") {
			return s
		}
		next := replaceRoot(p, src, dst)
		if next == p {
			return s
		}
		return (&url.URL{Scheme: "file", Path: next}).String()
	})
}

// Proxy transports should implement io.Closer so blocked I/O can be interrupted.
// The proxy owns these transports and closes them on EOF, failure or cancellation.
func proxy(ctx context.Context, localIn io.Reader, localOut io.Writer, remoteIn io.Reader, remoteOut io.Writer, rewrite func([]byte, bool) ([]byte, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() {
		for _, stream := range []any{localIn, remoteIn, localOut, remoteOut} {
			if c, ok := stream.(io.Closer); ok {
				_ = c.Close()
			}
		}
	}()
	done := make(chan error, 2)
	var mu sync.Mutex
	copyFrames := func(in io.Reader, out io.Writer, toRemote bool) {
		reader := bufio.NewReader(in)
		for {
			if ctx.Err() != nil {
				done <- ctx.Err()
				return
			}
			b, err := ReadFrame(reader)
			if err == nil {
				b, err = rewrite(b, toRemote)
			}
			if err == nil {
				mu.Lock()
				err = WriteFrame(out, b)
				mu.Unlock()
			}
			if err != nil {
				done <- err
				return
			}
		}
	}
	go copyFrames(localIn, remoteOut, true)
	go copyFrames(remoteIn, localOut, false)
	select {
	case <-ctx.Done():
		return nil
	case err := <-done:
		if errors.Is(err, io.EOF) || ctx.Err() != nil {
			return nil
		}
		return err
	}
}

func ProxyLSP(ctx context.Context, localIn io.Reader, localOut io.Writer, remoteIn io.Reader, remoteOut io.Writer, localRoot, remoteRoot string) error {
	return proxy(ctx, localIn, localOut, remoteIn, remoteOut, func(b []byte, remote bool) ([]byte, error) {
		return RewriteLSPURIs(b, localRoot, remoteRoot, remote)
	})
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

var sshEndpoint = regexp.MustCompile(`^[A-Za-z0-9_@][A-Za-z0-9_.@-]*$`)

func GuestLSPCommand(ep config.Endpoint, remoteWorkspace string) []string {
	if !sshEndpoint.MatchString(ep.SSH) {
		return nil
	}
	return []string{"ssh", "-T", "-o", "BatchMode=yes", ep.SSH,
		"cd " + quote(remoteWorkspace) + " && developer=$(xcode-select -p) && export PATH=\"$developer/usr/bin:$developer/Toolchains/XcodeDefault.xctoolchain/usr/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" && exec xcrun sourcekit-lsp"}
}
