# ==============================================================================
# STAGE 1: Builder (whisper-cli + Go server)
# ==============================================================================
FROM ubuntu:latest AS builder

RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential cmake git ca-certificates golang-go \
    && rm -rf /var/lib/apt/lists/*

# 1. Build whisper-cli with native CPU vectorization (static linking)
WORKDIR /src/whisper.cpp
COPY whisper/whisper.cpp .

RUN cmake -B build \
    -DCMAKE_BUILD_TYPE=Release \
    -DBUILD_SHARED_LIBS=OFF \
    -DGGML_AVX2=ON \
    -DGGML_FMA=ON \
    -DGGML_F16C=ON \
    -DWHISPER_BUILD_TESTS=OFF \
    -DWHISPER_BUILD_EXAMPLES=ON \
    && cmake --build build --config Release --target whisper-cli -j$(nproc)

# 2. Build Go server binary (pure Go, CGO disabled)
WORKDIR /src/app
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w" -o /bin/server ./cmd/main.go

# ==============================================================================
# STAGE 2: Minimal, secure production runtime
# ==============================================================================
FROM ubuntu:latest AS runtime

RUN apt-get update && apt-get install -y --no-install-recommends \
    ffmpeg ca-certificates curl libgomp1 \
    && rm -rf /var/lib/apt/lists/* /var/cache/apt/*

RUN groupadd -g 10001 appgroup && \
    useradd -u 10001 -g appgroup -s /bin/false -m appuser

WORKDIR /app

COPY --from=builder /src/whisper.cpp/build/bin/whisper-cli /usr/local/bin/whisper-cli
COPY --from=builder /bin/server /app/server

RUN mkdir -p /app/recordings /app/audio /app/transcripts /app/summaries /app/models && \
    chown -R appuser:appgroup /app

USER appuser
EXPOSE 7575

HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
    CMD curl -f http://localhost:7575/health || exit 1

ENTRYPOINT ["/app/server"]
