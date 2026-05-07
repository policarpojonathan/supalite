FROM node:22-alpine AS ui-builder
WORKDIR /app/ui
COPY ui/package.json ui/package-lock.json* ./
RUN npm install
COPY ui/ ./
RUN npm run build

FROM golang:1.22-alpine AS go-builder
WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY . ./
COPY --from=ui-builder /app/ui/dist ./ui/dist
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/supalite ./cmd/supalite

FROM alpine:3.20
WORKDIR /app
RUN mkdir -p /app/data
COPY --from=go-builder /out/supalite /app/supalite
COPY --from=ui-builder /app/ui/dist /app/ui/dist
ENV PORT=3000
ENV DB_PATH=/app/data/database.db
ENV ADMIN_PASSWORD=admin
ENV ENABLE_REST_API=true
EXPOSE 3000
ENTRYPOINT ["/app/supalite"]
