FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
RUN CGO_ENABLED=0 go build -tags nomsgpack -trimpath -o /abac .
FROM alpine:3.22
COPY --from=build /abac /usr/local/bin/abac
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/abac"]
