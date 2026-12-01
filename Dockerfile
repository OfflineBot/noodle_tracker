FROM golang:1.27-alpine AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tracker .

FROM alpine:3.22
RUN apk add --no-cache tzdata \
    && adduser -D -u 10001 tracker && mkdir -p /data && chown tracker:tracker /data
COPY --from=build /out/tracker /app/tracker
# The page that shows the notes; plain files, no build step.
COPY frontend /app/frontend
ENV TRACKER_ADDR=0.0.0.0:19081 \
    TRACKER_DATA_DIR=/data \
    TRACKER_FRONTEND_DIR=/app/frontend \
    TZ=Europe/Berlin
EXPOSE 19081
VOLUME /data
USER tracker
WORKDIR /app
ENTRYPOINT ["/app/tracker"]
