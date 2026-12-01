#!/bin/sh
# hosted_forward_probe.sh IMAGE: CI only (`make hosted-image-test`). Runs the forwarder probe
# (hosted_forward_probe_inner.sh) inside the built image: concurrency, half-close and a 25 s hold.
# It needs Docker and no network (--network none). Exit: 0 all pass or skipped, 1 a case failed,
# 2 usage or Docker missing.
set -u
[ $# -eq 1 ] || { echo "usage: hosted_forward_probe.sh IMAGE" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
docker=${DOCKER:-docker}
command -v "$docker" >/dev/null 2>&1 || { echo "hosted_forward_probe: $docker not found"; exit 2; }
exec "$docker" run --rm --network none --entrypoint /bin/sh \
  -v "$root/scripts/hosted_forward_probe_inner.sh:/probe.sh:ro" "$1" /probe.sh
