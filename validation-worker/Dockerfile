# syntax=docker/dockerfile:1
FROM golang:1.25.1-bookworm AS go-build
WORKDIR /src
ENV CGO_ENABLED=0
RUN GOBIN=/out go install github.com/pdfcpu/pdfcpu/cmd/pdfcpu@v0.15.0
COPY go.mod *.go ./
RUN go test ./... && go build -trimpath -ldflags='-s -w' -o /out/validation-worker . \
    && go test -c -o /out/worker-tests .

FROM mcr.microsoft.com/dotnet/sdk:8.0-bookworm-slim AS office-build
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates gcc libc6-dev libseccomp-dev \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
RUN git init . && git remote add origin https://github.com/mikeebowen/OOXML-Validator.git \
    && git fetch --depth=1 origin 326f9071a692168952bc4cb2cd9c91412ec6dcba \
    && git checkout --detach FETCH_HEAD \
    && test "$(git rev-parse HEAD)" = 326f9071a692168952bc4cb2cd9c91412ec6dcba
RUN dotnet publish OOXMLValidatorCLI/OOXMLValidatorCLI.csproj -c Release -f net8.0 \
    --self-contained false -p:PublishSingleFile=false -p:PublishReadyToRun=false -o /out/ooxml \
    && cp LICENSE /out/ooxml/UPSTREAM-LICENSE
COPY sandbox/launcher.c /src/launcher.c
RUN gcc -O2 -Wall -Wextra -Werror -D_FORTIFY_SOURCE=2 -fstack-protector-strong \
    -Wl,-z,relro,-z,now -o /out/validator-sandbox launcher.c -lseccomp

FROM mcr.microsoft.com/dotnet/runtime:8.0-bookworm-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends libseccomp2 \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir /work && chown 10001:10001 /work
COPY --from=go-build /out/pdfcpu /out/validation-worker /usr/local/bin/
COPY --from=office-build /out/ooxml /opt/ooxml
COPY --from=office-build /out/validator-sandbox /usr/local/bin/
ENV VALIDATION_WORKER_ADDR=:8080 VALIDATION_WORKER_TMP_DIR=/tmp \
    VALIDATION_WORKER_MAX_BYTES=268435456 VALIDATION_WORKER_CONCURRENCY=2 \
    VALIDATION_WORKER_TIMEOUT_SECONDS=45 VALIDATION_WORKER_UPLOAD_TIMEOUT_SECONDS=30 \
    GOMEMLIMIT=128MiB GOMAXPROCS=2 DOTNET_EnableDiagnostics=0
WORKDIR /work
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/validation-worker"]

# The production image depends on this stage, so real CLI behavior and the
# no-network sandbox are exercised on every build, on the target architecture.
FROM runtime AS integration
COPY --from=go-build /out/worker-tests /usr/local/bin/worker-tests
ENV INTEGRATION=1 PDFCPU_BIN=/usr/local/bin/pdfcpu \
    OOXML_VALIDATOR_BIN=/opt/ooxml/OOXMLValidatorCLI \
    SANDBOX_BIN=/usr/local/bin/validator-sandbox
RUN /usr/local/bin/worker-tests -test.v

FROM runtime AS final
COPY --from=integration /usr/local/bin/validation-worker /usr/local/bin/validation-worker
