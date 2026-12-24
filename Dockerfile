FROM golang:1.26.12-alpine AS build
ENV GOMAXPROCS=2 CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
COPY *.go ./
RUN go build -p 1 -trimpath -o /repo-context .

FROM alpine:3.23
RUN apk add --no-cache git
COPY --from=build /repo-context /usr/local/bin/
USER 65532:65532
WORKDIR /repo
HEALTHCHECK CMD kill -0 1 || exit 1
ENTRYPOINT ["repo-context"]
CMD ["serve"]
