#define _GNU_SOURCE
#include <errno.h>
#include <linux/seccomp.h>
#include <seccomp.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <unistd.h>

static void fail(void) { perror("validator sandbox"); exit(125); }
static void limit(int resource, rlim_t value) {
    struct rlimit r = {value, value};
    if (setrlimit(resource, &r)) fail();
}

int main(int argc, char **argv) {
    if (argc < 4) return 125;
    char *end;
    unsigned long cpu = strtoul(argv[1], &end, 10);
    if (*end || !cpu || cpu > 601) return 125;
    unsigned long long bytes = strtoull(argv[2], &end, 10);
    if (*end || !bytes || bytes > (1ULL << 30)) return 125;
    // CoreCLR probes a 2 TiB sparse memfd for its double mapper. The kernel
    // still enforces RLIMIT_FSIZE with EFBIG; ignoring SIGXFSZ lets the runtime
    // handle that failure instead of dying before validation begins.
    if (signal(SIGXFSZ, SIG_IGN) == SIG_ERR) fail();
    limit(RLIMIT_CPU, cpu);
    limit(RLIMIT_FSIZE, bytes);
    limit(RLIMIT_NOFILE, 128);
    limit(RLIMIT_CORE, 0);
    if (prctl(PR_SET_PDEATHSIG, SIGKILL) || prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)) fail();

    // The filter survives exec and threads. No sockets, io_uring networking,
    // namespace escapes, or process inspection, even on an internal network.
    const char *blocked[] = {"socket", "socketpair", "connect", "bind", "listen",
        "accept", "accept4", "sendto", "sendmsg", "sendmmsg", "recvfrom",
        "recvmsg", "recvmmsg", "io_uring_setup", "io_uring_enter", "io_uring_register",
        "ptrace", "process_vm_readv", "process_vm_writev", "bpf", "mount", "umount2",
        "unshare", "setns", "open_by_handle_at", "name_to_handle_at", "userfaultfd"};
    scmp_filter_ctx filter = seccomp_init(SCMP_ACT_ALLOW);
    if (!filter) fail();
    for (size_t i = 0; i < sizeof(blocked)/sizeof(blocked[0]); i++) {
        int syscall = seccomp_syscall_resolve_name(blocked[i]);
        if (syscall != __NR_SCMP_ERROR && seccomp_rule_add(filter, SCMP_ACT_ERRNO(EPERM), syscall, 0)) fail();
    }
    if (seccomp_load(filter)) fail();
    seccomp_release(filter);
    execv(argv[3], &argv[3]);
    fail();
}
