package docker_manager

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/stretchr/testify/require"
)

func TestRunUserServiceExecCommandsStopsReadingWhenCanceled(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.47/containers/task/exec":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"Id":"exec-id"}`)
		case "/v1.47/exec/exec-id/start":
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack exec stream: %v", err)
				return
			}
			defer conn.Close()
			_, _ = fmt.Fprint(rw, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			_, _ = io.WriteString(stdcopy.NewStdWriter(rw, stdcopy.Stdout), "ready")
			_ = rw.Flush()
			<-release
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer close(release)

	manager, err := CreateDockerManager([]client.Opt{
		client.WithHost("tcp://" + strings.TrimPrefix(server.URL, "http://")),
		client.WithVersion("1.47"),
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	done := make(chan error, 1)
	go func() {
		_, err := manager.RunUserServiceExecCommands(ctx, "task", "", []string{"sleep", "60"}, writer)
		_ = writer.CloseWithError(err)
		done <- err
	}()
	buf := make([]byte, len("ready"))
	_, err = io.ReadFull(reader, buf)
	require.NoError(t, err)
	require.Equal(t, "ready", string(buf))

	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("exec still waiting for Docker to close output after cancellation")
	}
}
