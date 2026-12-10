FROM node:22-bookworm-slim

COPY --chmod=755 build-repo.sh /usr/local/bin/build-repo.sh

ENTRYPOINT ["/usr/local/bin/build-repo.sh"]
