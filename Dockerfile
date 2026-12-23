# Runtime-only image. The binary is built outside this Dockerfile (GoReleaser or
# `go build`) and copied in, so no toolchain, shell, or package manager ships in
# the final image. The base is pinned by the multi-arch *index* digest.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

ARG TARGETPLATFORM

LABEL org.opencontainers.image.title="packtrace" \
      org.opencontainers.image.description="Battery reports from Car Scanner exports" \
      org.opencontainers.image.source="https://github.com/tamcore/packtrace" \
      org.opencontainers.image.base.name="gcr.io/distroless/static-debian12:nonroot"

COPY --chown=65532:65532 ${TARGETPLATFORM}/packtrace /usr/local/bin/packtrace

COPY DEPENDENCY_LICENSES.txt THIRD_PARTY_NOTICES.md /licenses/packtrace/

# Numeric nonroot uid/gid so the image works with read-only root filesystems and
# `runAsNonRoot` admission policies that cannot resolve names.
USER 65532:65532

VOLUME ["/data"]

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/packtrace"]
CMD ["serve", "--listen", ":8080", "--data", "/data"]
