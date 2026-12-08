package lua

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPopenCloseReapsAfterFlushError(t *testing.T) {
	const child = "GOPHER_LUA_TEST_POPEN_FLUSH"
	if os.Getenv(child) == "1" {
		if os.Stdin.Close() != nil {
			os.Exit(1)
		}
		if _, err := os.Stdout.WriteString("ready"); err != nil {
			os.Exit(1)
		}
		os.Exit(7)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestPopenCloseReapsAfterFlushError$")
	cmd.Env = append(os.Environ(), child+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()

	L := NewState()
	defer L.Close()
	handle := L.NewUserData()
	handle.Value = &lFile{pp: cmd, stdin: stdin, writer: stdin}
	L.SetMetatable(handle, L.GetTypeMetatable(lFileClass))
	L.SetGlobal("pipe", handle)
	if err := L.DoString(`assert(pipe:setvbuf("full", 64)); assert(pipe:write("buffered"))`); err != nil {
		t.Fatal(err)
	}

	ready := make([]byte, len("ready"))
	if _, err := io.ReadFull(stdout, ready); err != nil {
		t.Fatal(err)
	}
	_, writeErr := stdin.Write([]byte("probe"))
	if writeErr == nil {
		t.Fatal("write to closed pipe succeeded")
	}
	if err := L.GPCall(fileClose, handle); err == nil || !strings.Contains(err.Error(), writeErr.Error()) {
		t.Fatalf("file:close() error = %v, want %q", err, writeErr)
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 7 {
		t.Fatalf("subprocess state = %v, want exit status 7", cmd.ProcessState)
	}
}
