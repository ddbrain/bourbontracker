FROM golang:1.27 AS builder
LABEL maintainer="spahrj@gmail.com"
LABEL org.opencontainers.image.source="https://github.com/jeffspahr/bourbontracker"

ARG TARGETPLATFORM
ARG BUILDPLATFORM
ARG TARGETOS
ARG GO_LDFLAGS
ARG GO_TAGS

WORKDIR /go/src/github.com/jeffspahr/bourbontracker/
COPY go.mod go.sum ./
COPY pkg/ ./pkg/
COPY cmd/ ./cmd/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
		go build \
#			-ldflags "$GO_LDFLAGS" -tags="$GO_TAGS" -a \
			-o tracker ./cmd/tracker

FROM alpine:3.25.0
RUN apk --no-cache add ca-certificates \
	&& adduser -D -H -u 10001 tracker
WORKDIR /app
# Program and data files are owned by root and read-only to the runtime user.
COPY stores products.json nc-products.json ./
COPY --from=builder /go/src/github.com/jeffspahr/bourbontracker/tracker .
# Inventory files are written to /app/out; mount a host directory there to keep them.
# The NC output doubles as the Wake County refresh cache between runs.
RUN mkdir /app/out && chown tracker:tracker /app/out
USER 10001:10001
ENTRYPOINT ["/app/tracker", "-output-va", "/app/out/inventory-va.json", "-output-nc", "/app/out/inventory-nc.json"]
