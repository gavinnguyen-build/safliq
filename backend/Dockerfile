# Safliq API + keeper. Build from the repo root:
#   docker build -f backend/Dockerfile -t safliq-api .
# Run with secrets from the environment and keys mounted read-only (docs/DEPLOY.md).
FROM golang:1.27 AS build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -o /out/api ./cmd/api

FROM gcr.io/distroless/static-debian12
WORKDIR /app/backend
COPY --from=build /out/api /app/backend/api
# The validated Cover v2 result and its sample (the model is refit from it at start, same split).
COPY backend/data/calibration_v3.json backend/data/sample_v3.json backend/data/sample_onchain_24h.json /app/backend/data/
COPY deployments/ /app/deployments/
ENV LISTEN=0.0.0.0:8080 DEPLOYMENT_FILE=../deployments/devnet.json REPLAY_FILE=../deployments/replay.json
EXPOSE 8080
ENTRYPOINT ["/app/backend/api"]
