FROM golang:1.23-bookworm

# The environment of the task: the Go toolchain, python3 for the verifier and
# the git tooling used by the harness. The image is built from the public
# golang image; the task itself needs no network at run time.
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update \
 && apt-get install -y --no-install-recommends python3 ca-certificates git \
 && rm -rf /var/lib/apt/lists/*

ENV PATH=/usr/local/go/bin:$PATH \
    GOTOOLCHAIN=local \
    GOFLAGS=-mod=mod \
    CGO_ENABLED=1

WORKDIR /workspace
COPY workspace/ /workspace/

# the baseline is kept in a separate directory so that the verifier can
# compare the candidate against the pristine implementation
RUN cp -a /workspace /opt/window-baseline \
 && rm -rf /opt/window-baseline/.git \
 && go build ./... \
 && go vet ./... \
 && gofmt -l flow && go test ./flow -run TestVisible -count=1

CMD ["/bin/bash"]
