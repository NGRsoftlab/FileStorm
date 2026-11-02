package validation

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type remoteTestServer struct {
	root              string
	config            Config
	authAttempts      atomic.Int64
	passwordAttempts  atomic.Int64
	keyAttempts       atomic.Int64
	forbiddenRequests atomic.Int64
	pause             atomic.Bool
	release           chan struct{}
	listener          net.Listener
	mu                sync.Mutex
	connections       map[net.Conn]bool
	wg                sync.WaitGroup
}

type remoteTestChannel struct {
	ssh.Channel
	server *remoteTestServer
}

func (c remoteTestChannel) Write(p []byte) (int, error) {
	if c.server.pause.Load() {
		<-c.server.release
	}
	return c.Channel.Write(p)
}

func newRemoteTestServer(t *testing.T) *remoteTestServer {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, portString, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portString)
	if err != nil {
		t.Fatal(err)
	}
	s := &remoteTestServer{
		root: root, listener: listener, release: make(chan struct{}), connections: make(map[net.Conn]bool),
		config: Config{Host: host, Port: port, Username: "fixture-user", AuthMethod: "password", Password: "test-password-never-echo", Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()), Folders: []string{root}, Recursive: true, MaxFileMB: 1, TimeoutSeconds: 3},
	}
	serverConfig := &ssh.ServerConfig{
		AuthLogCallback: func(_ ssh.ConnMetadata, _ string, _ error) { s.authAttempts.Add(1) },
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			s.passwordAttempts.Add(1)
			if meta.User() == s.config.Username && string(password) == s.config.Password {
				return nil, nil
			}
			return nil, errors.New("rejected secret test-password-never-echo")
		},
		PublicKeyCallback: func(meta ssh.ConnMetadata, _ ssh.PublicKey) (*ssh.Permissions, error) {
			s.keyAttempts.Add(1)
			if meta.User() == s.config.Username {
				return nil, nil
			}
			return nil, errors.New("rejected")
		},
	}
	serverConfig.AddHostKey(signer)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.connections[conn] = true
			s.mu.Unlock()
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { _ = conn.Close(); s.mu.Lock(); delete(s.connections, conn); s.mu.Unlock() }()
				serverConn, chans, reqs, err := ssh.NewServerConn(conn, serverConfig)
				if err != nil {
					return
				}
				defer serverConn.Close()
				go ssh.DiscardRequests(reqs)
				for incoming := range chans {
					if incoming.ChannelType() != "session" {
						_ = incoming.Reject(ssh.UnknownChannelType, "only SFTP")
						continue
					}
					channel, requests, err := incoming.Accept()
					if err != nil {
						continue
					}
					s.wg.Add(1)
					go func() {
						defer s.wg.Done()
						defer channel.Close()
						for request := range requests {
							var subsystem struct{ Name string }
							if request.Type != "subsystem" || ssh.Unmarshal(request.Payload, &subsystem) != nil || subsystem.Name != "sftp" {
								s.forbiddenRequests.Add(1)
								_ = request.Reply(false, nil)
								continue
							}
							_ = request.Reply(true, nil)
							server, err := sftp.NewServer(remoteTestChannel{Channel: channel, server: s}, sftp.ReadOnly(), sftp.WithServerWorkingDirectory(root))
							if err != nil {
								return
							}
							_ = server.Serve()
							_ = server.Close()
							return
						}
					}()
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		close(s.release)
		s.mu.Lock()
		for conn := range s.connections {
			_ = conn.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
		if n := s.forbiddenRequests.Load(); n != 0 {
			t.Errorf("client made %d non-SFTP requests", n)
		}
	})
	return s
}

func (s *remoteTestServer) put(t *testing.T, name string, data []byte) string {
	t.Helper()
	full := filepath.Join(s.root, name)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0600); err != nil {
		t.Fatal(err)
	}
	mtime := time.Unix(1700000000, 0)
	if err := os.Chtimes(full, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return full
}

func openTestRemote(t *testing.T, c Config) Remote {
	t.Helper()
	r, err := OpenRemote(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func listedTestFile(t *testing.T, r Remote, name string) RemoteFile {
	t.Helper()
	files, err := r.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name == name {
			return file
		}
	}
	t.Fatalf("file %q not listed", name)
	return RemoteFile{}
}

func TestRemoteProbeAndPinBeforeAuthentication(t *testing.T) {
	s := newRemoteTestServer(t)
	fingerprint, err := ProbeFingerprint(context.Background(), s.config.Host, s.config.Port)
	if err != nil || fingerprint != s.config.Fingerprint {
		t.Fatalf("probe: %q, %v", fingerprint, err)
	}
	if got := s.authAttempts.Load(); got != 0 {
		t.Fatalf("probe attempted authentication %d times", got)
	}
	wrong := s.config
	wrong.Fingerprint = "SHA256:" + strings.Repeat("A", 43)
	if _, err := OpenRemote(context.Background(), wrong); !errors.Is(err, errRemotePin) {
		t.Fatalf("pin mismatch: %v", err)
	}
	if got := s.authAttempts.Load(); got != 0 {
		t.Fatalf("mismatched pin attempted authentication %d times", got)
	}
	for _, pin := range []string{"", "MD5:00", "SHA256:bad"} {
		wrong.Fingerprint = pin
		if _, err := OpenRemote(context.Background(), wrong); err == nil {
			t.Fatal("accepted invalid fingerprint")
		}
	}
	r := openTestRemote(t, s.config)
	if s.passwordAttempts.Load() != 1 {
		t.Fatal("password authentication was not used")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteInMemoryPrivateKey(t *testing.T) {
	s := newRemoteTestServer(t)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, encrypted := range []bool{false, true} {
		t.Run(fmt.Sprint(encrypted), func(t *testing.T) {
			c := s.config
			c.AuthMethod, c.Password = "key", ""
			var block *pem.Block
			if encrypted {
				c.Passphrase = "private-passphrase-never-echo"
				block, err = ssh.MarshalPrivateKeyWithPassphrase(key, "fixture", []byte(c.Passphrase))
			} else {
				block, err = ssh.MarshalPrivateKey(key, "fixture")
			}
			if err != nil {
				t.Fatal(err)
			}
			c.PrivateKey = string(pem.EncodeToMemory(block))
			openTestRemote(t, c)
			if encrypted {
				c.Passphrase = "wrong-passphrase-never-echo"
				_, err = OpenRemote(context.Background(), c)
				if err == nil || strings.Contains(err.Error(), c.Passphrase) || strings.Contains(err.Error(), c.PrivateKey) {
					t.Fatalf("key parse error not sanitized: %v", err)
				}
			}
		})
	}
	if s.keyAttempts.Load() == 0 || s.passwordAttempts.Load() != 0 {
		t.Fatal("unexpected authentication methods")
	}
}

func TestRemoteListRecursionSymlinksAndLiteralNames(t *testing.T) {
	s := newRemoteTestServer(t)
	s.put(t, "top.txt", []byte("top"))
	s.put(t, "sub/nested.txt", []byte("nested"))
	literal := "$(touch never-created);' quoted.txt"
	s.put(t, literal, []byte("literal"))
	outside := t.TempDir()
	for name, target := range map[string]string{"file-link": filepath.Join(s.root, "top.txt"), "dir-link": filepath.Join(s.root, "sub"), "outside-link": outside} {
		if err := os.Symlink(target, filepath.Join(s.root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, recursive := range []bool{false, true} {
		c := s.config
		c.Recursive = recursive
		// The root is canonicalized, and overlapping roots must not duplicate files.
		c.Folders = []string{s.root + "/sub/..", s.root}
		r := openTestRemote(t, c)
		files, err := r.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, f := range files {
			names = append(names, f.Name)
			if !strings.HasPrefix(f.Path, s.root+"/") {
				t.Errorf("noncanonical file path: %s", f.Path)
			}
		}
		want := []string{"top.txt", literal}
		if recursive {
			want = append(want, "nested.txt")
		}
		slices.Sort(names)
		slices.Sort(want)
		if !slices.Equal(names, want) {
			t.Fatalf("names %v; want %v", names, want)
		}
		file := listedTestFile(t, r, literal)
		var dst bytes.Buffer
		if err := r.Download(context.Background(), file, &dst, 1024); err != nil {
			t.Fatal(err)
		}
		if dst.String() != "literal" {
			t.Fatal("literal path not downloaded")
		}
	}
	if _, err := os.Stat(filepath.Join(s.root, "never-created")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("shell-like filename was interpreted")
	}
}

func TestRemotePartialFoldersAndChecks(t *testing.T) {
	s := newRemoteTestServer(t)
	s.put(t, "readable.txt", []byte("ok"))
	link := filepath.Join(s.root, "root-link")
	if err := os.Symlink(s.root, link); err != nil {
		t.Fatal(err)
	}
	c := s.config
	c.Folders = []string{filepath.Join(s.root, "missing"), s.root, link}
	r := openTestRemote(t, c)
	files, err := r.List(context.Background())
	if err == nil || len(files) != 1 || files[0].Name != "readable.txt" {
		t.Fatalf("partial list: %v, %v", files, err)
	}
	checks, err := TestRemote(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 3 || checks[0].OK || !checks[1].OK || checks[2].OK || checks[0].Error == "" {
		t.Fatalf("folder checks: %+v", checks)
	}
	for i, check := range checks {
		if check.Path != c.Folders[i] {
			t.Fatal("folder identity lost")
		}
	}
}

func TestRemoteDownloadIntegrityAndLimits(t *testing.T) {
	s := newRemoteTestServer(t)
	data := bytes.Repeat([]byte("harmless\n"), 9000)
	full := s.put(t, "data.txt", data)
	r := openTestRemote(t, s.config)
	f := listedTestFile(t, r, "data.txt")
	var dst bytes.Buffer
	if err := r.Download(context.Background(), f, &dst, f.Size); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dst.Bytes(), data) {
		t.Fatal("download byte mismatch")
	}
	dst.Reset()
	if err := r.Download(context.Background(), f, &dst, f.Size-1); !errors.Is(err, ErrTooLarge) || dst.Len() != 0 {
		t.Fatalf("download limit: %v", err)
	}
	mtime := f.MTime.Add(2 * time.Second)
	if err := os.Chtimes(full, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if err := r.Download(context.Background(), f, &dst, 1<<20); !errors.Is(err, ErrFileChanged) || dst.Len() != 0 {
		t.Fatalf("pre-download change: %v", err)
	}
	s.put(t, "empty.txt", nil)
	empty := listedTestFile(t, r, "empty.txt")
	if err := r.Download(context.Background(), empty, io.Discard, 0); err != nil {
		t.Fatalf("empty download: %v", err)
	}
	s.put(t, "large.txt", make([]byte, (1<<20)+1))
	large := listedTestFile(t, r, "large.txt")
	if err := r.Download(context.Background(), large, io.Discard, 2<<20); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("configured size limit: %v", err)
	}
}

type remoteHookWriter struct {
	bytes.Buffer
	once sync.Once
	hook func()
}

func (w *remoteHookWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.once.Do(w.hook)
	return n, err
}

func TestRemoteChangesDuringDownload(t *testing.T) {
	for _, change := range []string{"mtime", "truncate", "grow", "replace", "symlink"} {
		t.Run(change, func(t *testing.T) {
			s := newRemoteTestServer(t)
			data := bytes.Repeat([]byte("safe"), 20000)
			full := s.put(t, "changing.txt", data)
			r := openTestRemote(t, s.config)
			f := listedTestFile(t, r, "changing.txt")
			dst := &remoteHookWriter{hook: func() {
				var err error
				switch change {
				case "mtime":
					err = os.Chtimes(full, f.MTime.Add(2*time.Second), f.MTime.Add(2*time.Second))
				case "truncate":
					err = os.Truncate(full, 32768)
				case "grow":
					err = os.WriteFile(full, append(data, 'x'), 0600)
				case "replace":
					replacement := s.put(t, "replacement.txt", []byte("new"))
					err = os.Rename(replacement, full)
				case "symlink":
					outside := filepath.Join(t.TempDir(), "outside.txt")
					if err = os.WriteFile(outside, []byte("outside"), 0600); err == nil {
						err = os.Remove(full)
					}
					if err == nil {
						err = os.Symlink(outside, full)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}}
			err := r.Download(context.Background(), f, dst, f.Size)
			if !errors.Is(err, ErrFileChanged) {
				t.Fatalf("%s not detected: %v", change, err)
			}
			if change == "grow" && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("growth over limit not detected: %v", err)
			}
			if int64(dst.Len()) > f.Size {
				t.Fatal("wrote beyond limit")
			}
		})
	}
}

func TestRemoteRejectsPathsOutsideRootAndChangedAncestors(t *testing.T) {
	s := newRemoteTestServer(t)
	s.put(t, "sub/file.txt", []byte("inside"))
	r := openTestRemote(t, s.config)
	f := listedTestFile(t, r, "file.txt")
	for _, name := range []string{s.root + "-neighbor/file.txt", s.root + "/../file.txt", "relative.txt", s.root + "/sub/file.txt\x00"} {
		bad := f
		bad.Path = name
		if err := r.Download(context.Background(), bad, io.Discard, 100); err == nil {
			t.Fatalf("accepted unsafe path %q", name)
		}
	}
	if err := os.Rename(filepath.Join(s.root, "sub"), filepath.Join(s.root, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(s.root, "old"), filepath.Join(s.root, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := r.Download(context.Background(), f, io.Discard, 100); !errors.Is(err, ErrFileChanged) {
		t.Fatalf("symlink ancestor accepted: %v", err)
	}
}

func TestRemoteScanLimits(t *testing.T) {
	t.Run("depth", func(t *testing.T) {
		s := newRemoteTestServer(t)
		name := ""
		for i := 0; i <= remoteMaxDepth+1; i++ {
			s.put(t, filepath.Join(name, "file.txt"), []byte("safe"))
			name = filepath.Join(name, "sub")
		}
		r := openTestRemote(t, s.config)
		files, err := r.List(context.Background())
		if !errors.Is(err, errRemoteDepthLimit) || len(files) != remoteMaxDepth+1 {
			t.Fatalf("depth limit: files=%d, %v", len(files), err)
		}
	})
	t.Run("entries", func(t *testing.T) {
		s := newRemoteTestServer(t)
		for i := 0; i <= remoteMaxEntries; i++ {
			if err := os.Symlink("nonexistent", filepath.Join(s.root, fmt.Sprintf("entry-%05d", i))); err != nil {
				t.Fatal(err)
			}
		}
		r := openTestRemote(t, s.config)
		files, err := r.List(context.Background())
		if !errors.Is(err, errRemoteScanLimit) || len(files) != 0 {
			t.Fatalf("entry limit: files=%d, %v", len(files), err)
		}
	})
}

func TestRemoteCancellationAndDeadlines(t *testing.T) {
	for _, operation := range []string{"list", "download", "configured-timeout"} {
		t.Run(operation, func(t *testing.T) {
			s := newRemoteTestServer(t)
			s.put(t, "file.txt", []byte("safe"))
			c := s.config
			c.TimeoutSeconds = 1
			r := openTestRemote(t, c)
			f := listedTestFile(t, r, "file.txt")
			s.pause.Store(true)
			ctx := context.Background()
			if operation != "configured-timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
			}
			started := time.Now()
			var err error
			if operation == "list" {
				_, err = r.List(ctx)
			} else {
				err = r.Download(ctx, f, io.Discard, 100)
			}
			if err == nil || time.Since(started) > 2*time.Second {
				t.Fatalf("operation was not bounded: %v", err)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("deadline identity lost: %v", err)
			}
		})
	}
	t.Run("cancel-and-reuse", func(t *testing.T) {
		s := newRemoteTestServer(t)
		s.put(t, "file.txt", []byte("safe"))
		r := openTestRemote(t, s.config)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := r.List(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation: %v", err)
		}
		if _, err := r.List(context.Background()); err != nil {
			t.Fatalf("already canceled operation broke healthy connection: %v", err)
		}
	})
}

func TestRemoteHandshakeCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { <-stop; _ = conn.Close() }()
		}
	}()
	host, portString, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portString)
	for _, probe := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		started := time.Now()
		if probe {
			_, err = ProbeFingerprint(ctx, host, port)
		} else {
			_, err = OpenRemote(ctx, Config{Host: host, Port: port, Username: "fixture", AuthMethod: "password", Password: "secret", Fingerprint: "SHA256:" + strings.Repeat("A", 43)})
		}
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > time.Second {
			t.Fatalf("handshake not bounded: %v", err)
		}
	}
}

type remoteDelayedDeadlineContext struct {
	context.Context
	deadline time.Time
}

func (c remoteDelayedDeadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestRemoteDeadlineBeforeContextTimer(t *testing.T) {
	// Reproduce a socket timing out while ctx.Err still reports nil.
	ctx := remoteDelayedDeadlineContext{Context: context.Background(), deadline: time.Now().Add(-time.Second)}
	if ctx.Err() != nil {
		t.Fatal("fixture must model a pending context timer")
	}
	if err := remoteError(ctx, "remote path unavailable"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline identity lost before timer callback: %v", err)
	}
}

func TestRemoteSFTPStartupDeadline(t *testing.T) {
	s := newRemoteTestServer(t)
	s.pause.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := OpenRemote(ctx, s.config)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > time.Second {
		t.Fatalf("SFTP startup was not bounded: %v", err)
	}
}

func TestRemoteCancelBlockedOperationAndClose(t *testing.T) {
	for _, closeConnection := range []bool{false, true} {
		t.Run(fmt.Sprint(closeConnection), func(t *testing.T) {
			s := newRemoteTestServer(t)
			s.put(t, "file.txt", []byte("safe"))
			r := openTestRemote(t, s.config)
			file := listedTestFile(t, r, "file.txt")
			s.pause.Store(true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- r.Download(ctx, file, io.Discard, 100) }()
			// Synchronize with the operation gate, not a timing-dependent sleep.
			remote := r.(*sftpRemote)
			deadline := time.Now().Add(time.Second)
			for len(remote.gate) == 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if len(remote.gate) == 0 {
				t.Fatal("operation did not start")
			}
			queuedCtx, queuedCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			_, queuedErr := r.List(queuedCtx)
			queuedCancel()
			if !errors.Is(queuedErr, context.DeadlineExceeded) {
				t.Fatalf("queued operation ignored cancellation: %v", queuedErr)
			}
			if closeConnection {
				_ = r.Close()
			} else {
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("interrupted operation succeeded")
				}
				if !closeConnection && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation identity lost: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("interrupted operation remained blocked")
			}
		})
	}
}

func TestRemoteCancelDuringCopy(t *testing.T) {
	s := newRemoteTestServer(t)
	s.put(t, "file.txt", bytes.Repeat([]byte("safe"), 20000))
	r := openTestRemote(t, s.config)
	file := listedTestFile(t, r, "file.txt")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dst := &remoteHookWriter{hook: cancel}
	err := r.Download(ctx, file, dst, file.Size)
	if !errors.Is(err, context.Canceled) || dst.Len() > 32768 {
		t.Fatalf("copy continued after cancellation: bytes=%d, %v", dst.Len(), err)
	}
}

func TestRemoteSanitizedAuthenticationError(t *testing.T) {
	s := newRemoteTestServer(t)
	c := s.config
	c.Password = "wrong-password-never-echo"
	_, err := OpenRemote(context.Background(), c)
	if err == nil {
		t.Fatal("wrong password accepted")
	}
	for _, secret := range []string{c.Password, s.config.Password, "rejected secret"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("error contains secret or server error text")
		}
	}
}
