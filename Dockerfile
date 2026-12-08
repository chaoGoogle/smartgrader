# 阶段 1：构建 React + TypeScript 生产前端
FROM node:20-alpine AS frontend-builder
WORKDIR /build/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# 阶段 2：编译纯 Go 静态单二进制后端（CGO_ENABLED=0，零外部 C 依赖）
FROM golang:1.24-alpine AS backend-builder
WORKDIR /build/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /build/smartgrader-server ./cmd/server

# 阶段 3：最小化非特权运行时（单容器承载 Go 后端 + 静态前端）
FROM alpine:3.21
WORKDIR /app

RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -s /sbin/nologin smartgrader

COPY --from=backend-builder /build/smartgrader-server /app/backend/smartgrader-server
COPY --from=frontend-builder /build/frontend/dist /app/frontend/dist

RUN mkdir -p /app/data/storage && chown -R smartgrader:smartgrader /app

USER smartgrader
WORKDIR /app/backend

ENV PORT=8000
ENV SMARTGRADER_DATABASE_URL=sqlite:////app/data/smartgrader.db
ENV SMARTGRADER_STORAGE_DIR=/app/data/storage

EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8000/api/health > /dev/null || exit 1

CMD ["/app/backend/smartgrader-server"]
