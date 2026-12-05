# 阶段 1：构建 React + TypeScript 生产前端
FROM node:20-slim AS frontend-builder
WORKDIR /build/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# 阶段 2：Python 3.11 + libvips 运行时（单容器承载 FastAPI + 静态前端）
FROM python:3.11-slim
WORKDIR /app

RUN apt-get update && apt-get install -y --no-install-recommends libvips42 \
    && rm -rf /var/lib/apt/lists/*

COPY backend/requirements.txt ./backend/requirements.txt
RUN pip install --no-cache-dir -r ./backend/requirements.txt

COPY backend/ ./backend/
COPY --from=frontend-builder /build/frontend/dist ./frontend/dist

ENV PYTHONPATH=/app/backend
ENV SMARTGRADER_DATABASE_URL=sqlite:////app/data/smartgrader.db
ENV SMARTGRADER_STORAGE_DIR=/app/data/storage

EXPOSE 8000
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000"]
