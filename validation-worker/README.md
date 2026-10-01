# Validation Worker

Standalone Go HTTP worker. Build context is **this directory**, with no root
module dependency. The main application owns Compose and deployment.

## HTTP Contract

Every route requires `Authorization: Bearer $VALIDATION_WORKER_TOKEN`.
The token must be at least 32 bytes, with no surrounding whitespace.
Default listener: `:8080`; internal application URL: `http://validation-worker:8080`.

`POST /validate?format=pdf&pdf_mode=strict&timeout_seconds=45`

`POST /validate?format=docx&office_version=Office2021&timeout_seconds=45`

Send **raw file bytes**, not multipart or a JSON envelope. Content-Type is
optional. Compressed HTTP bodies are rejected. Uploaded names, paths, passwords,
and arbitrary CLI arguments are not accepted.

```json
{"status":"valid","details":"...","validator":"pdfcpu","version":"v0.15.0"}
```

The four fields are always strings on validation responses. Status is one of
`valid`, `invalid`, `unsupported`, `password_required`, or `error`.
`version` identifies the validator build, not the selected Office target.
For OOXML it is `2.1.3+326f9071a692168952bc4cb2cd9c91412ec6dcba` and
`validator` is `OOXML-Validator`. Before a validator is selected, errors use
`validator: validation-worker`, `version: 1`.

- PDF modes: `strict` (default), `relaxed`. No link or signature-network checks.
- Office targets: `Office2007`, `Office2010`, `Office2013`, `Office2016`,
  `Office2019`, `Office2021` (default), `Microsoft365`.
- Office formats: `docx`, `docm`, `dotx`, `dotm`, `xlsx`, `xlsm`, `xltx`, `xltm`,
  `xlam`, `pptx`, `pptm`, `potx`, `potm`, `ppam`, `ppsm`, `ppsx`.
- `timeout_seconds`: optional integer **5 through 300**, overriding the
  validation deadline, not the separate upload deadline.
- Only send `pdf_mode` for PDF and `office_version` for Office. Unknown,
  duplicate, mismatched, or malformed query parameters are rejected.

HTTP status mapping:

| HTTP | Meaning |
| --- | --- |
| 200 | Completed validation, including invalid/password-required/unsupported containers |
| 400 | Bad options (`unsupported`), empty file (`invalid`), incomplete upload (`error`) |
| 401 | Missing/incorrect bearer token (`error`) |
| 404 / 405 | Unknown route / incorrect method (`error`) |
| 408 | Upload deadline (`error`) |
| 413 | Upload byte limit (`error`) |
| 415 | Multipart or HTTP compression (`unsupported`) |
| 429 | All upload/validation slots occupied (`error`, `Retry-After: 1`) |
| 500 | Validator crash, output overflow, storage failure, missing executable (`error`) |
| 504 | Validation deadline or request cancellation (`error`, if client still connected) |

### Health

Authenticated `GET /health` returns 200 only when both validator executables
and the sandbox executable exist and have executable permissions; otherwise 503.
The server remains available when a CLI is missing. Health is an availability
check, not a per-request self-test or a dynamic binary version probe.

```json
{
  "status": "ready",
  "ready": true,
  "validators": {
    "pdfcpu": {"ready": true, "version": "v0.15.0"},
    "ooxml": {"ready": true, "version": "2.1.3+326f9071a692168952bc4cb2cd9c91412ec6dcba"}
  },
  "sandbox_ready": true
}
```

The unavailable status is `not_ready`. Authentication/method errors use the
same four-string error contract as validation.

## Pinned Validators

- pdfcpu [`v0.15.0`](https://github.com/pdfcpu/pdfcpu/tree/v0.15.0), built with Go
  module checksum verification. Actual invocation:
  `pdfcpu validate --mode strict --conf disable --offline /tmp/.../input.pdf`.
  Success requires exit zero **and** the `validation ok` marker (the pinned
  CLI writes normal validation diagnostics to stderr). Password diagnostics are
  classified separately; process crashes are never classified as valid.
- Official [mikeebowen/OOXML-Validator](https://github.com/mikeebowen/OOXML-Validator/tree/326f9071a692168952bc4cb2cd9c91412ec6dcba)
  commit `326f9071a692168952bc4cb2cd9c91412ec6dcba`, version 2.1.3. Its unmodified
  CLI is compiled for .NET 8; its project pins Open XML SDK 3.2.0. Invocation:
  `OOXMLValidatorCLI /tmp/.../input.docx Office2021`.

**OOXML exit zero does not mean valid.** At this commit, valid files return `[]`,
schema/package failures return a nonempty JSON array, and some exceptions return
plain text, all with exit zero. Only a well-formed empty array counts as valid;
malformed/unrecognized output is an error. Actual CLI tests verify this behavior.
The upstream source opens packages read-only using the Open XML SDK, with no
Office application, macro interpreter, or document rendering involved.

This is structural/schema validation, not antivirus scanning, PDF/A certification,
digital-signature trust verification, or a guarantee a document is safe to open.
Office legacy binary containers are unsupported. The worker recognizes standard
encrypted OOXML when both encryption streams are in the initial CFB directory
sector; other OLE layouts conservatively return `unsupported`, not `valid`.
Passwords/decryption are not supported.

## Resource And Security Boundaries

- Stream uploads into per-request private directories; no in-memory file buffering.
  Enforce byte limits even without Content-Length; reject oversized declared lengths
  before disk writes. Remove temporary files on success, failure, timeout, and
  cooperative shutdown. Abrupt container death is cleaned up by ephemeral tmpfs.
- Limit the combined active uploads/validators to 2 by default (configurable 1-4).
  Reject overflow without queuing jobs. Cap accepted HTTP connections at 64,
  header read time at 5 seconds, headers at 16 KiB, and idle time at 15 seconds.
- Bound combined stdout/stderr to 1 MiB by default. Output overflow cancels the
  process group; malformed/truncated output never silently becomes valid.
- Cancel/kill the process group on client cancellation, timeout, output overflow,
  or worker shutdown. Child processes receive no token or inherited host environment.
- Linux launcher sets no-new-privileges, parent-death SIGKILL, CPU/file-size/open-file
  limits, and disables core dumps. Its inherited seccomp filter denies sockets,
  io_uring, process inspection, and namespace/mount operations. It fails closed
  if the filter cannot be installed. pdfcpu additionally uses `--offline`.
  The subprocess file-size limit is at least 64 MiB for .NET runtime scratch
  mappings, independently of smaller upload limits. Above that floor it matches
  the upload limit; the deployment tmpfs remains the aggregate disk boundary.
  `SIGXFSZ` is ignored so CoreCLR can handle rejected sparse memfd reservation
  attempts; the kernel still rejects oversize files with `EFBIG`. A Linux
  integration probe verifies this limit remains effective.
- Runtime runs as UID/GID 10001. Configure **read-only root**, **all capabilities
  dropped**, **no-new-privileges**, **pids_limit: 128**, **mem_limit: 1g**,
  **memswap_limit: 1g**, and **512 MiB tmpfs** at `/tmp` (mode 1777, nosuid,
  nodev, noexec) in the parent Compose deployment. Use `init: true` to reap
  orphaned grandchildren, and an **internal-only Docker network** with no published
  worker port. TLS belongs at a trusted external boundary, not this internal service.

The Docker memory limit is the hard aggregate RAM boundary, including tmpfs.
Go/.NET heap settings are additional pressure controls, not hard RSS limits.
Two maximum-size uploads alone fill 512 MiB, leaving no tmpfs headroom; lower
`VALIDATION_WORKER_MAX_BYTES` when simultaneous large uploads matter. Exhaustion
is reported as a storage error when possible; a container OOM can terminate the
worker before a JSON response. Configure restart policy and handle transport
failures in the caller. No hard aggregate RAM/disk guarantee is claimed when
running without the deployment limits. The subprocess filter supplements, not
replaces, the container security boundary and patched validator/runtime images.

## Configuration

| Environment | Default | Accepted |
| --- | --- | --- |
| `VALIDATION_WORKER_TOKEN` | required | at least 32 bytes |
| `VALIDATION_WORKER_ADDR` | `:8080` | listen address |
| `VALIDATION_WORKER_TMP_DIR` | `/tmp` | writable temporary directory |
| `VALIDATION_WORKER_MAX_BYTES` | `268435456` | 1 through 1073741824 |
| `VALIDATION_WORKER_CONCURRENCY` | `2` | 1 through 4 |
| `VALIDATION_WORKER_UPLOAD_TIMEOUT_SECONDS` | `30` | 1 through 600 |
| `VALIDATION_WORKER_TIMEOUT_SECONDS` | `45` | 1 through 300 |
| `VALIDATION_WORKER_MAX_OUTPUT_BYTES` | `1048576` | 1 through 8388608 |
| `PDFCPU_BIN` | `/usr/local/bin/pdfcpu` | trusted executable path |
| `OOXML_VALIDATOR_BIN` | `/opt/ooxml/OOXMLValidatorCLI` | trusted executable path |
| `VALIDATION_WORKER_SANDBOX` | `/usr/local/bin/validator-sandbox` | trusted executable path |

An empty sandbox setting uses the secure default; production has no no-sandbox
switch. Executable overrides are for trusted deployments; reported versions are
the build pins, so overrides must use those exact builds.

## Build And Test

From this directory:

```sh
go test -race ./...
go vet ./...
docker build -t mp-filegen-validation-worker .
```

The Dockerfile compiles both CLIs and the sandbox. Its required integration stage
runs valid DOCX/XLSX/PPTX against all seven Office targets, invalid OOXML with
zero exit status, valid/malformed/encrypted PDF, HTTP/auth/limits/cancellation
tests, and a network-denial probe under the actual Linux seccomp launcher.
The final image depends on that test stage. Do not deploy intermediate targets.
Base images track patched Go 1.25.1 and .NET 8 Debian images; validator source
pins are fixed. Resolve base-image digests in deployment for byte-level rebuilds.

To run real CLI tests on a development machine with the pinned binaries built:

```sh
INTEGRATION=1 \
PDFCPU_BIN=/absolute/path/to/pdfcpu \
OOXML_VALIDATOR_BIN=/absolute/path/to/OOXMLValidatorCLI \
go test -race -v ./...
```

`SANDBOX_BIN=/absolute/path/to/validator-sandbox` enables the Linux sandbox in
integration tests. Leaving it unset is only for development tests on macOS;
the production worker always requires the launcher. Local macOS tests do not
verify Docker runtime, cgroups, or Linux seccomp.
