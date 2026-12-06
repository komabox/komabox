FROM rust:1-trixie

RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    rustup target add wasm32-unknown-unknown \
    && cargo install --git https://github.com/Aidoku/aidoku-rs aidoku-cli

RUN apt-get update && apt-get install -y --no-install-recommends zip \
    && rm -rf /var/lib/apt/lists/*

COPY --chmod=755 build-repo.sh /usr/local/bin/build-repo.sh

ENTRYPOINT ["/usr/local/bin/build-repo.sh"]
