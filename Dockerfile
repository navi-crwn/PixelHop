# Two stages: build a static binary, then ship it on a distroless base (~46 MB image).
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/navi-crwn/pixelhop/internal/app.Version=${VERSION}" -o /pixelhop ./cmd/pixelhop && mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /pixelhop /pixelhop
# A new named volume takes over the owner of this folder, so the user below can write to it.
COPY --from=build --chown=65532:65532 /data /data
# So that PIXELHOP_DATA=./data, as .env.example has it, is the mounted /data and not a folder inside the container.
WORKDIR /
ENV PIXELHOP_DATA=/data PIXELHOP_ADDR=:8080
VOLUME /data
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/pixelhop"]
