# Multi-stage build for the micro-agent binary. llama-server is not included;
# it must be running separately (e.g. on the host). Set LLAMA_URL in env or
# config to point at it (e.g. http://host.docker.internal:8080).
FROM golang:1.25-alpine AS builder
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /ua ./cmd/ua

FROM alpine:3.21
RUN apk --no-cache add ca-certificates sudo \
	&& adduser -D -h /home/app app \
	&& echo 'app ALL=(ALL) NOPASSWD: /sbin/apk' > /etc/sudoers.d/app \
	&& chmod 0440 /etc/sudoers.d/app
WORKDIR /home/app
COPY --from=builder /ua /home/app/ua
RUN chown -R app:app /home/app
USER app
ENTRYPOINT ["./ua"]
