package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type served struct {
	sock string
	errc chan error
	stop context.CancelFunc
}

func runtimeDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func serve(t *testing.T, o Options) served {
	t.Helper()
	if o.Root == "" {
		o.Root = tree(t)
	}
	if o.Environ == nil {
		o.Environ = []string{"XDG_RUNTIME_DIR=" + runtimeDir(t)}
	}
	o.Version = "test"
	o.Now = time.Now
	o.Quiet = time.Millisecond
	ready := make(chan *server, 1)
	o.ready = func(s *server) { ready <- s }
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- Serve(ctx, o) }()
	select {
	case s := <-ready:
		t.Cleanup(func() {
			cancel()
			<-errc
		})
		return served{sock: s.sock, errc: errc, stop: cancel}
	case err := <-errc:
		cancel()
		t.Fatalf("serve: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not start")
	}
	return served{}
}

func TestTheDaemonAnswersItsOwnUser(t *testing.T) {
	s := serve(t, Options{})
	time.Sleep(5 * time.Millisecond)
	a := Ask(s.sock, "test")
	if !a.Known || !a.Quiet {
		t.Fatalf("answer %+v, want known and quiet", a)
	}
	st, err := Query(s.sock, "test")
	if err != nil || st.PID != os.Getpid() || st.Watches == 0 {
		t.Fatalf("status %+v, %v", st, err)
	}
	info, err := os.Lstat(s.sock)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v, %v, want 0600", info.Mode(), err)
	}
	dir, err := os.Lstat(filepath.Dir(s.sock))
	if err != nil || dir.Mode().Perm() != 0o700 {
		t.Fatalf("socket folder mode %v, %v, want 0700", dir.Mode(), err)
	}
}

func TestAPeerOfAnotherUidGetsNoAnswer(t *testing.T) {
	s := serve(t, Options{uid: os.Getuid() + 1})
	if a := Ask(s.sock, "test"); a.Known {
		t.Fatalf("a peer of another uid got %+v", a)
	}
}

func TestAnotherBuildGetsUnknown(t *testing.T) {
	s := serve(t, Options{})
	a := Ask(s.sock, "another")
	if a.Known || !strings.Contains(a.Reason, "another shinsoku build") {
		t.Fatalf("answer %+v, want unknown for another build", a)
	}
}

func TestALooseSocketFolderIsRefused(t *testing.T) {
	rt := runtimeDir(t)
	must(t, os.Mkdir(filepath.Join(rt, "shinsoku"), 0o755))
	must(t, os.Chmod(filepath.Join(rt, "shinsoku"), 0o755))
	err := Serve(context.Background(), Options{Root: tree(t), Version: "test", Now: time.Now, Environ: []string{"XDG_RUNTIME_DIR=" + rt}})
	if err == nil || !strings.Contains(err.Error(), "0700") {
		t.Fatalf("serve in a 0755 folder: %v", err)
	}
	if _, err := call(filepath.Join(rt, "shinsoku", "x.sock"), opToken, Executable("test")); !errors.Is(err, errUnsafe) {
		t.Fatalf("a client used a 0755 folder: %v", err)
	}
}

func TestALooseSocketIsRefusedByTheClient(t *testing.T) {
	s := serve(t, Options{})
	must(t, os.Chmod(s.sock, 0o666))
	if a := Ask(s.sock, "test"); a.Known {
		t.Fatal("a client used a socket of mode 0666")
	}
}

func TestTheDaemonExitsWhenIdle(t *testing.T) {
	s := serve(t, Options{Idle: 50 * time.Millisecond})
	select {
	case err := <-s.errc:
		s.errc <- err
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon did not exit when idle")
	}
	if _, err := os.Lstat(s.sock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the socket is left behind: %v", err)
	}
}

func TestStopEndsTheDaemon(t *testing.T) {
	s := serve(t, Options{})
	must(t, Stop(s.sock, "test"))
	select {
	case err := <-s.errc:
		s.errc <- err
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not end the daemon")
	}
	if a := Ask(s.sock, "test"); a.Known {
		t.Fatal("a stopped daemon answered")
	}
}

func TestASecondDaemonOnTheSameTreeIsRefused(t *testing.T) {
	rt := runtimeDir(t)
	root := tree(t)
	serve(t, Options{Root: root, Environ: []string{"XDG_RUNTIME_DIR=" + rt}})
	err := Serve(context.Background(), Options{Root: root, Version: "test", Now: time.Now, Environ: []string{"XDG_RUNTIME_DIR=" + rt}})
	if err == nil || !strings.Contains(err.Error(), "already answers") {
		t.Fatalf("second daemon: %v", err)
	}
}

func TestAStaleSocketIsReplaced(t *testing.T) {
	rt := runtimeDir(t)
	root := tree(t)
	first := serve(t, Options{Root: root, Environ: []string{"XDG_RUNTIME_DIR=" + rt}})
	first.stop()
	<-first.errc
	first.errc <- nil
	fd, err := listen(first.sock)
	must(t, err)
	must(t, syscall.Close(fd))
	if _, err := os.Lstat(first.sock); err != nil {
		t.Fatalf("no stale socket to replace: %v", err)
	}
	s := serve(t, Options{Root: root, Environ: []string{"XDG_RUNTIME_DIR=" + rt}})
	if a := Ask(s.sock, "test"); !a.Known {
		t.Fatalf("answer %+v after replacing a stale socket", a)
	}
}

func TestEnabled(t *testing.T) {
	cases := []struct {
		env  []string
		want bool
	}{
		{nil, true},
		{[]string{"SHINSOKU_DAEMON=off"}, false},
		{[]string{"CI=true"}, false},
		{[]string{"CI=1"}, false},
		{[]string{"CI=false"}, true},
		{[]string{"CI=true", "SHINSOKU_DAEMON=on"}, true},
		{[]string{"SHINSOKU_DAEMON=on", "SHINSOKU_DAEMON=off"}, false},
	}
	for _, c := range cases {
		if got := Enabled(c.env); got != c.want {
			t.Errorf("Enabled(%v) = %v, want %v", c.env, got, c.want)
		}
	}
}

func TestTheDaemonOfAnUnsupportedFileSystemDoesNotStart(t *testing.T) {
	if _, err := os.Stat("/proc/self"); err != nil {
		t.Fatal("procfs is missing")
	}
	err := Serve(context.Background(), Options{Root: "/proc/self", Version: "test", Now: time.Now, Environ: []string{"XDG_RUNTIME_DIR=" + runtimeDir(t)}})
	if err == nil || !strings.Contains(err.Error(), "file system") {
		t.Fatalf("serve on procfs: %v", err)
	}
}

func TestOldRecordsArePruned(t *testing.T) {
	dir := t.TempDir()
	for i := range maxRecords + 5 {
		must(t, writeRecord(filepath.Join(dir, strconv.Itoa(i)+".json"), Record{Schema: recordSchema}, true))
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) > maxRecords {
		t.Fatalf("%d records kept, want at most %d", len(entries), maxRecords)
	}
	if _, err := os.Stat(filepath.Join(dir, strconv.Itoa(maxRecords+4)+".json")); err != nil {
		t.Fatalf("the newest record was pruned: %v", err)
	}
}

func TestASocketPathPastTheKernelLimitStillAnswers(t *testing.T) {
	rt := filepath.Join(runtimeDir(t), strings.Repeat("d", 60), strings.Repeat("e", 60))
	must(t, os.MkdirAll(rt, 0o700))
	s := serve(t, Options{Environ: []string{"XDG_RUNTIME_DIR=" + rt}})
	if len(s.sock) <= maxSockPath {
		t.Fatalf("the socket path has %d bytes, want more than %d", len(s.sock), maxSockPath)
	}
	if a := Ask(s.sock, "test"); !a.Known {
		t.Fatalf("answer %+v, want known", a)
	}
}

func TestADaemonThatDoesNotAnswerStillHoldsTheTree(t *testing.T) {
	rt := runtimeDir(t)
	root := tree(t)
	environ := []string{"XDG_RUNTIME_DIR=" + rt}
	first := serve(t, Options{Root: root, Environ: environ})
	must(t, os.Remove(first.sock))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 1)
	errc := make(chan error, 1)
	go func() {
		errc <- Serve(ctx, Options{Root: root, Version: "test", Now: time.Now, Environ: environ, ready: func(*server) { started <- struct{}{} }})
	}()
	select {
	case <-started:
		cancel()
		<-errc
		t.Fatal("a second daemon started while the first runs")
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "does not answer") {
			t.Fatalf("second daemon: %v", err)
		}
	}
}

func TestAnExitingDaemonLeavesAnotherSocketInPlace(t *testing.T) {
	rt := runtimeDir(t)
	first := serve(t, Options{Environ: []string{"XDG_RUNTIME_DIR=" + rt}})
	must(t, os.Remove(first.sock))
	fd, err := listen(first.sock)
	must(t, err)
	t.Cleanup(func() { _ = syscall.Close(fd) })
	var before syscall.Stat_t
	must(t, syscall.Lstat(first.sock, &before))
	first.stop()
	err = <-first.errc
	first.errc <- err
	var after syscall.Stat_t
	if err := syscall.Lstat(first.sock, &after); err != nil || after.Ino != before.Ino {
		t.Fatalf("the exiting daemon removed a socket it did not bind: %v", err)
	}
}
