FROM golang:alpine AS builder
WORKDIR /app
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o gateway .

FROM scratch
COPY --from=builder /app/gateway /gateway
ENV PORT=8090
EXPOSE 8090
ENTRYPOINT ["/gateway"]
