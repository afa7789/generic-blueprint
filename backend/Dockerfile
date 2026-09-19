FROM golang:1.25-alpine

WORKDIR /app

# Install air for hot-reload in dev
# Pinned: air >= v1.67.4 requires go >= 1.26.0 and this image ships
# golang 1.25 with GOTOOLCHAIN=local, so @latest breaks the dev stack build.
RUN go install github.com/air-verse/air@v1.67.0

COPY go.mod go.sum ./
# The kit modules are separate Go modules wired through `replace ... => ./kit/<name>`
# in go.mod, so their trees must exist before the module graph can be resolved.
COPY kit/ ./kit/
RUN go mod download

COPY . .

EXPOSE 8080

CMD ["air", "-c", ".air.toml"]
