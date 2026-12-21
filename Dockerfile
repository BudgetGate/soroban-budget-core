# The released Linux binary on distroless static: CA certificates, a non-root user and nothing
# else, not even a shell. The release workflow builds it from dist/ for linux/amd64 and
# linux/arm64 (see .github/workflows/release.yml); it does not compile anything.
# The base is pinned by digest (the multi-platform index of static-debian12:nonroot, 2026-12-21).
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG TARGETARCH
COPY --chmod=0755 dist/budget-core-linux-${TARGETARCH} /usr/local/bin/budget-core
USER 65532:65532
# Mount your files here; relative paths in the arguments then work as on the host.
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/budget-core"]
