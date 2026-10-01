package validation

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

var (
	ErrFileChanged      = errors.New("remote file changed")
	ErrTooLarge         = errors.New("remote file exceeds size limit")
	errRemoteScanLimit  = errors.New("remote scan exceeds 10000 entries")
	errRemoteDepthLimit = errors.New("remote scan exceeds depth 32")
	errRemotePath       = errors.New("remote path is not a regular file or directory within its configured root")
	errRemotePin        = errors.New("SSH host fingerprint mismatch")
	errProbeComplete    = errors.New("SSH fingerprint probe complete")
)

const (
	remoteMaxEntries            = 10000
	remoteMaxDepth              = 32
	remoteDefaultTimeout        = 30 * time.Second
	remoteDefaultMaxBytes int64 = 100 * 1024 * 1024
)

type RemoteFile struct {
	Path  string
	Name  string
	Size  int64
	MTime time.Time
}

// Remote uses only read-only SFTP operations. Cancellation closes the connection;
// open another Remote to continue after an interrupted operation.
type Remote interface {
	List(context.Context) ([]RemoteFile, error)
	Download(context.Context, RemoteFile, io.Writer, int64) error
	Close() error
}

type FolderCheck struct {
	Path  string `json:"path"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type remoteRoot struct {
	configured string
	canonical  string
	err        error
}

type sftpRemote struct {
	conn      net.Conn
	ssh       *ssh.Client
	sftp      *sftp.Client
	roots     []remoteRoot
	recursive bool
	maxBytes  int64
	timeout   time.Duration
	gate      chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

// OpenRemote requires an explicitly confirmed SHA256 fingerprint. Authentication
// is performed by SSH only after the constant-time host-key check succeeds.
func OpenRemote(ctx context.Context, c Config) (Remote, error) {
	pin, err := remotePin(c.Fingerprint)
	if err != nil {
		return nil, err
	}
	address, err := remoteAddress(c.Host, c.Port)
	if err != nil {
		return nil, err
	}
	if c.Username == "" || strings.ContainsRune(c.Username, 0) {
		return nil, errors.New("SSH username is required")
	}
	if len(c.Folders) > remoteMaxEntries {
		return nil, errRemoteScanLimit
	}
	if c.TimeoutSeconds < 0 || c.MaxFileMB < 0 {
		return nil, errors.New("invalid remote limits")
	}
	timeout := remoteDefaultTimeout
	if c.TimeoutSeconds > 0 {
		// Bound duration arithmetic and even callers without a context deadline.
		timeout = time.Duration(min(c.TimeoutSeconds, 300)) * time.Second
	}
	maxBytes := remoteDefaultMaxBytes
	if c.MaxFileMB > 0 {
		if int64(c.MaxFileMB) > (1<<63-1)/(1024*1024) {
			return nil, errors.New("invalid remote size limit")
		}
		maxBytes = int64(c.MaxFileMB) * 1024 * 1024
	}
	var auth ssh.AuthMethod
	switch c.AuthMethod {
	case "password":
		auth = ssh.Password(c.Password)
	case "key":
		var signer ssh.Signer
		if c.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(c.PrivateKey), []byte(c.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(c.PrivateKey))
		}
		if err != nil {
			return nil, errors.New("unable to parse SSH private key")
		}
		auth = ssh.PublicKeys(signer)
	default:
		return nil, errors.New("unsupported SSH authentication method")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, remoteError(ctx, "SSH connection failed")
	}
	stop := remoteWatch(ctx, conn)
	ok := false
	defer func() {
		stop()
		if !ok {
			_ = conn.Close()
		}
	}()
	pinFailed := false
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, address, &ssh.ClientConfig{
		User: c.Username,
		Auth: []ssh.AuthMethod{auth},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			actual := sha256.Sum256(key.Marshal())
			if subtle.ConstantTimeCompare(pin, actual[:]) != 1 {
				pinFailed = true
				return errRemotePin
			}
			return nil
		},
	})
	if err != nil {
		if pinFailed {
			return nil, errRemotePin
		}
		return nil, remoteError(ctx, "SSH handshake or authentication failed")
	}
	client := ssh.NewClient(sshConn, chans, reqs)
	sftpClient, err := sftp.NewClient(client, sftp.UseConcurrentReads(false))
	if err != nil {
		return nil, remoteError(ctx, "SFTP subsystem unavailable")
	}
	r := &sftpRemote{
		conn: conn, ssh: client, sftp: sftpClient, recursive: c.Recursive,
		maxBytes: maxBytes, timeout: timeout, gate: make(chan struct{}, 1), closed: make(chan struct{}),
	}
	for _, folder := range c.Folders {
		root := remoteRoot{configured: folder}
		root.canonical, root.err = r.resolveRoot(folder)
		r.roots = append(r.roots, root)
		if contextErr := remoteContextError(ctx); contextErr != nil {
			return nil, contextErr
		}
	}
	stop()
	if contextErr := remoteContextError(ctx); contextErr != nil {
		return nil, contextErr
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, errors.New("SSH connection closed")
	}
	ok = true
	return r, nil
}

// ProbeFingerprint deliberately aborts in HostKeyCallback, before SSH user
// authentication. Its result is untrusted until manually confirmed by the caller.
func ProbeFingerprint(ctx context.Context, host string, port int) (string, error) {
	address, err := remoteAddress(host, port)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, remoteDefaultTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return "", remoteError(ctx, "SSH fingerprint probe connection failed")
	}
	defer conn.Close()
	stop := remoteWatch(ctx, conn)
	defer stop()
	fingerprint := ""
	_, _, _, err = ssh.NewClientConn(conn, address, &ssh.ClientConfig{
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fingerprint = ssh.FingerprintSHA256(key)
			return errProbeComplete
		},
	})
	if contextErr := remoteContextError(ctx); contextErr != nil {
		return "", contextErr
	}
	if fingerprint != "" && errors.Is(err, errProbeComplete) {
		return fingerprint, nil
	}
	return "", remoteError(ctx, "SSH fingerprint probe failed")
}

func TestRemote(ctx context.Context, c Config) ([]FolderCheck, error) {
	remote, err := OpenRemote(ctx, c)
	if err != nil {
		return nil, err
	}
	defer remote.Close()
	r := remote.(*sftpRemote)
	return r.checkFolders(ctx)
}

func remotePin(fingerprint string) ([]byte, error) {
	if !strings.HasPrefix(fingerprint, "SHA256:") {
		return nil, errors.New("confirmed SSH SHA256 fingerprint is required")
	}
	encoded := strings.TrimPrefix(fingerprint, "SHA256:")
	pin, err := base64.RawStdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.New("invalid SSH SHA256 fingerprint")
	}
	return pin, nil
}

func remoteAddress(host string, port int) (string, error) {
	if host == "" || strings.ContainsAny(host, "\x00\r\n\t /\\") {
		return "", errors.New("invalid SSH host")
	}
	if port == 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		return "", errors.New("invalid SSH port")
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

// Never expose server-supplied error text: it may echo credentials or arbitrary
// strings. Only locally generated errors and context sentinels reach callers.
func remoteError(ctx context.Context, message string) error {
	if err := remoteContextError(ctx); err != nil {
		return err
	}
	return errors.New(message)
}

func remoteContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The socket deadline can wake before the context timer's callback runs.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func remoteWatch(ctx context.Context, conn net.Conn) func() {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = conn.Close(); close(done) })
	var once sync.Once
	return func() {
		once.Do(func() {
			if !stop() {
				<-done
			}
		})
	}
}

func (r *sftpRemote) begin(ctx context.Context) (context.Context, func(error) error, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	select {
	case r.gate <- struct{}{}:
	case <-ctx.Done():
		cancel()
		return nil, nil, ctx.Err()
	case <-r.closed:
		cancel()
		return nil, nil, errors.New("remote connection closed")
	}
	select {
	case <-r.closed:
		<-r.gate
		cancel()
		return nil, nil, errors.New("remote connection closed")
	default:
	}
	if ctx.Err() != nil {
		<-r.gate
		cancel()
		return nil, nil, ctx.Err()
	}
	stop := remoteWatch(ctx, r.conn)
	finish := func(err error) error {
		stop()
		if contextErr := remoteContextError(ctx); contextErr != nil {
			_ = r.conn.Close()
			err = errors.Join(err, contextErr)
		}
		_ = r.conn.SetDeadline(time.Time{})
		cancel()
		<-r.gate
		return err
	}
	return ctx, finish, nil
}

func (r *sftpRemote) Close() error {
	r.closeOnce.Do(func() {
		close(r.closed)
		// Closing the transport first also interrupts any blocked SFTP request.
		_ = r.conn.Close()
		_ = r.sftp.Close()
		_ = r.ssh.Close()
	})
	return nil
}

func (r *sftpRemote) resolveRoot(folder string) (string, error) {
	if folder == "" || strings.ContainsRune(folder, 0) {
		return "", errors.New("invalid remote folder")
	}
	folder = path.Clean(folder)
	info, err := r.sftp.Lstat(folder)
	if err != nil {
		return "", errors.New("remote folder unavailable")
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errRemotePath
	}
	canonical, err := r.sftp.RealPath(folder)
	if err != nil || !path.IsAbs(canonical) || strings.ContainsRune(canonical, 0) {
		return "", errors.New("cannot canonicalize remote folder")
	}
	canonical = path.Clean(canonical)
	if _, err = r.checkedPath(canonical, canonical); err != nil {
		return "", err
	}
	return canonical, nil
}

func remoteWithin(root, name string) bool {
	return name == root || strings.HasPrefix(name, strings.TrimSuffix(root, "/")+"/")
}

// Lstat each component below the canonical root; RealPath additionally detects
// redirection outside the root. SFTP v3 has no atomic open-with-O_NOFOLLOW API.
func (r *sftpRemote) checkedPath(root, name string) (os.FileInfo, error) {
	if !path.IsAbs(name) || path.Clean(name) != name || strings.ContainsRune(name, 0) || !remoteWithin(root, name) {
		return nil, errRemotePath
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(name, root), "/")
	parts := []string{}
	if rel != "" {
		parts = strings.Split(rel, "/")
	}
	if len(parts) > remoteMaxDepth+1 {
		return nil, errRemoteDepthLimit
	}
	current := root
	info, err := r.sftp.Lstat(current)
	if err != nil {
		return nil, errors.New("remote path unavailable")
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errRemotePath
	}
	for i, part := range parts {
		current = path.Join(current, part)
		info, err = r.sftp.Lstat(current)
		if err != nil {
			return nil, errors.New("remote path unavailable")
		}
		if info.Mode()&os.ModeSymlink != 0 || (i < len(parts)-1 && !info.IsDir()) {
			return nil, errRemotePath
		}
	}
	canonical, err := r.sftp.RealPath(name)
	if err != nil || canonical != name || !remoteWithin(root, canonical) {
		return nil, errRemotePath
	}
	return info, nil
}

func (r *sftpRemote) checkFolders(ctx context.Context) (checks []FolderCheck, err error) {
	ctx, finish, err := r.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { err = finish(err) }()
	for _, root := range r.roots {
		check := FolderCheck{Path: root.configured}
		folderErr := root.err
		if folderErr == nil {
			_, folderErr = r.checkedPath(root.canonical, root.canonical)
		}
		if folderErr == nil {
			var entries []os.FileInfo
			entries, folderErr = r.sftp.ReadDirContext(ctx, root.canonical)
			if folderErr != nil {
				folderErr = remoteError(ctx, "cannot read remote folder")
			}
			if len(entries) > remoteMaxEntries {
				folderErr = errors.Join(folderErr, errRemoteScanLimit)
			}
		}
		check.OK = folderErr == nil
		if folderErr != nil {
			check.Error = folderErr.Error()
		}
		checks = append(checks, check)
	}
	return checks, nil
}

func (r *sftpRemote) List(ctx context.Context) (files []RemoteFile, err error) {
	ctx, finish, err := r.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { err = finish(err) }()
	seen := make(map[string]bool)
	count := 0
	var scan func(string, string, int) error
	scan = func(root, dir string, depth int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if depth > remoteMaxDepth {
			return errRemoteDepthLimit
		}
		if _, e := r.checkedPath(root, dir); e != nil {
			return e
		}
		entries, readErr := r.sftp.ReadDirContext(ctx, dir)
		var scanErr error
		if readErr != nil {
			scanErr = remoteError(ctx, "cannot read remote folder")
		}
		for _, entry := range entries {
			if count >= remoteMaxEntries {
				return errors.Join(scanErr, errRemoteScanLimit)
			}
			count++
			if ctx.Err() != nil {
				return errors.Join(scanErr, ctx.Err())
			}
			name := entry.Name()
			if name == "" || name == "." || name == ".." || path.Base(name) != name || strings.ContainsRune(name, 0) {
				scanErr = errors.Join(scanErr, errRemotePath)
				continue
			}
			if entry.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if !entry.IsDir() && !entry.Mode().IsRegular() {
				continue
			}
			full := path.Join(dir, name)
			info, e := r.checkedPath(root, full)
			if e != nil {
				scanErr = errors.Join(scanErr, e)
				continue
			}
			if info.IsDir() {
				if r.recursive {
					e = scan(root, full, depth+1)
					scanErr = errors.Join(scanErr, e)
					if errors.Is(e, errRemoteScanLimit) || ctx.Err() != nil {
						return scanErr
					}
				}
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}
			if info.Size() < 0 {
				scanErr = errors.Join(scanErr, errors.New("invalid remote file size"))
				continue
			}
			if !seen[full] {
				seen[full] = true
				files = append(files, RemoteFile{Path: full, Name: name, Size: info.Size(), MTime: info.ModTime()})
			}
		}
		return scanErr
	}
	if len(r.roots) == 0 {
		return nil, errors.New("no remote folders configured")
	}
	for i, root := range r.roots {
		folderErr := root.err
		if folderErr == nil {
			folderErr = scan(root.canonical, root.canonical, 0)
		}
		if folderErr != nil {
			err = errors.Join(err, fmt.Errorf("remote folder %d: %w", i+1, folderErr))
		}
		if errors.Is(folderErr, errRemoteScanLimit) || ctx.Err() != nil {
			break
		}
	}
	return files, err
}

func remoteMatches(info os.FileInfo, file RemoteFile) bool {
	return info.Mode().IsRegular() && info.Size() == file.Size && info.ModTime().Equal(file.MTime)
}

// Download writes at most the lesser of limit and the configured size limit.
// The caller must discard partial output on any error. As with io.Copy, dst.Write
// must itself return; an arbitrary blocking io.Writer cannot be interrupted.
func (r *sftpRemote) Download(ctx context.Context, file RemoteFile, dst io.Writer, limit int64) (err error) {
	ctx, finish, err := r.begin(ctx)
	if err != nil {
		return err
	}
	defer func() { err = finish(err) }()
	if dst == nil || limit < 0 || file.Size < 0 {
		return errors.New("invalid remote download arguments")
	}
	limit = min(limit, r.maxBytes)
	if file.Size > limit {
		return ErrTooLarge
	}
	root := ""
	for _, candidate := range r.roots {
		if candidate.err == nil && remoteWithin(candidate.canonical, file.Path) && len(candidate.canonical) > len(root) {
			root = candidate.canonical
		}
	}
	if root == "" {
		return errRemotePath
	}
	before, err := r.checkedPath(root, file.Path)
	if err != nil {
		return errors.Join(ErrFileChanged, err)
	}
	if !remoteMatches(before, file) {
		return remoteChangedSize(before.Size(), limit)
	}
	f, err := r.sftp.Open(file.Path)
	if err != nil {
		return remoteError(ctx, "cannot open remote file for reading")
	}
	defer func() {
		if e := f.Close(); e != nil {
			err = errors.Join(err, remoteError(ctx, "cannot close remote file"))
		}
	}()
	before, err = f.Stat()
	if err != nil {
		return remoteError(ctx, "cannot stat open remote file")
	}
	if !remoteMatches(before, file) {
		return remoteChangedSize(before.Size(), limit)
	}
	if _, err = r.checkedPath(root, file.Path); err != nil {
		return errors.Join(ErrFileChanged, err)
	}
	buf := make([]byte, 32*1024)
	var total int64
	var readErr error
	for total < file.Size {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, e := f.Read(buf[:min(int64(len(buf)), file.Size-total)])
		if n > 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			written, writeErr := dst.Write(buf[:n])
			if writeErr != nil || written != n {
				return errors.New("remote download destination write failed")
			}
			total += int64(n)
		}
		if e != nil {
			readErr = e
			break
		}
		if n == 0 {
			readErr = io.ErrNoProgress
			break
		}
	}
	var extra int
	if total == file.Size && (readErr == nil || errors.Is(readErr, io.EOF)) {
		extra, readErr = f.Read(buf[:1])
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	after, statErr := f.Stat()
	if statErr != nil {
		err = errors.Join(err, remoteError(ctx, "cannot stat downloaded remote file"))
	} else if !remoteMatches(after, file) {
		err = errors.Join(err, remoteChangedSize(after.Size(), limit))
	}
	afterPath, pathErr := r.checkedPath(root, file.Path)
	if pathErr != nil {
		err = errors.Join(err, ErrFileChanged, pathErr)
	} else if !remoteMatches(afterPath, file) {
		err = errors.Join(err, remoteChangedSize(afterPath.Size(), limit))
	}
	if total != file.Size || extra != 0 {
		err = errors.Join(err, ErrFileChanged)
	}
	if extra != 0 && total == limit {
		err = errors.Join(err, ErrTooLarge)
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		err = errors.Join(err, remoteError(ctx, "remote file read failed"))
	}
	if readErr == nil && extra == 0 {
		err = errors.Join(err, errors.New("remote file read made no progress"))
	}
	return err
}

func remoteChangedSize(size, limit int64) error {
	if size > limit {
		return errors.Join(ErrFileChanged, ErrTooLarge)
	}
	return ErrFileChanged
}
