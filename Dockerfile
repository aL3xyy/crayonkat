# The whole Go toolchain is only needed to build. Nothing of this stage ends
# up in the image except what's copied out of it below.
FROM golang:1.26.12 AS build
WORKDIR /src
# The dependencies on their own first: Docker keeps this step until go.mod or
# go.sum changes, so a code change doesn't download them again.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Without cgo the program needs no C library, so it runs in an empty image.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/crayonkat ./cmd/crayonkat \
	&& mkdir /out/data

# No shell and no package manager, only certificate authorities, time zones
# and a user that isn't root.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/crayonkat /crayonkat
COPY LICENSE THIRD_PARTY_NOTICES.txt /
# A new volume copies the owner of the folder it's mounted on. Without this
# it would belong to root, and CrayonKat couldn't write to it.
COPY --from=build --chown=nonroot:nonroot /out/data /data
WORKDIR /data
VOLUME /data
EXPOSE 8080
# A mapped port can't reach 127.0.0.1 inside the container, so it listens on
# every address. Flags added to docker run come after these and win.
ENTRYPOINT ["/crayonkat", "-monitors", "/data/monitors.json", "-addr", ":8080"]
