# GoReleaser or a local CGO_ENABLED=0 build supplies the static binary.
FROM scratch

ARG TARGETPLATFORM

LABEL org.opencontainers.image.title="packtrace" \
      org.opencontainers.image.description="Battery reports from Car Scanner exports" \
      org.opencontainers.image.source="https://github.com/tamcore/packtrace"

COPY --chown=65532:65532 ${TARGETPLATFORM}/packtrace /usr/local/bin/packtrace

COPY DEPENDENCY_LICENSES.txt THIRD_PARTY_NOTICES.md /licenses/packtrace/

# Preserve pgx defaults for connection strings that omit the database user.
ENV USER=nonroot HOME=/home/nonroot

# Numeric nonroot uid/gid so the image works with read-only root filesystems and
# `runAsNonRoot` admission policies that cannot resolve names.
USER 65532:65532

# BuildKit creates /data for this user. A new named volume takes the owner from here.
WORKDIR /data
WORKDIR /

VOLUME ["/data"]

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/packtrace"]
CMD ["serve", "--listen", ":8080", "--data", "/data"]
