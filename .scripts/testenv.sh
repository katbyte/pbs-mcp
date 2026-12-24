#!/usr/bin/env bash
# A throwaway Proxmox Backup Server for the live tests, in Docker.
#
#   eval "$(.scripts/testenv.sh up)"   # build it, start it, fill it with made-up backups, and print the live tests' settings as export lines
#   .scripts/testenv.sh logs           # what the server said
#   .scripts/testenv.sh down           # remove it
#
# Each suite gets a server of its own, so what one changes never meets the other's: PBS_TEST_CONTAINER names it and PBS_TEST_PORT is where it
# answers. Proxmox builds the server for x86-64 only. On an Arm machine Docker runs it under emulation, which is slower but works.
set -euo pipefail

name=${PBS_TEST_CONTAINER:-pbs-mcp-test}
port=${PBS_TEST_PORT:-18207}
here=$(cd "$(dirname "$0")/.." && pwd)

up() {
	echo "testenv: building the server" >&2
	docker build --platform linux/amd64 -q -t pbs-mcp-testpbs "$here/testpbs" > /dev/null
	docker rm -f "$name" > /dev/null 2>&1 || true

	# the server keeps its working state on a tmpfs, as systemd mounts one for it, and will not run without. host.docker.internal is this machine,
	# where a test listens for what the server sends out
	echo "testenv: starting $name on 127.0.0.1:$port" >&2
	docker run -d --platform linux/amd64 --name "$name" --tmpfs /run/proxmox-backup:rw,nosuid,nodev,noexec,uid=34,gid=34,mode=755 --add-host=host.docker.internal:host-gateway -p "127.0.0.1:$port:8007" pbs-mcp-testpbs > /dev/null

	# it is up once it asks for a token, which it takes 3 seconds to do on purpose
	local status=""
	for _ in $(seq 1 90); do
		status=$(curl -ks --max-time 10 -o /dev/null -w '%{http_code}' "https://127.0.0.1:$port/api2/json/version" || true)
		[ "$status" = 401 ] && break
		sleep 1
	done
	if [ "$status" != 401 ]; then
		echo "testenv: the server did not come up: it last answered $status" >&2
		exit 1
	fi

	echo "testenv: filling it with made-up backups" >&2
	echo "export PBS_TEST_SERVER='https://127.0.0.1:$port'"
	echo "export PBS_TEST_CONTAINER='$name'"
	# where on this machine the server can reach a test: loopback through Docker Desktop's and Colima's machine, Docker's own bridge on Linux
	if [ "$(uname)" = Linux ]; then
		echo "export PBS_TEST_LISTEN='$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}')'"
	else
		echo "export PBS_TEST_LISTEN='127.0.0.1'"
	fi
	docker exec "$name" furnish.sh | while IFS='=' read -r key value; do
		printf "export %s='%s'\n" "$key" "$value"
	done
}

case "${1:-}" in
	up) up ;;
	logs) docker logs "$name" 2>&1 | tail -200 ;;
	down) docker rm -f "$name" > /dev/null 2>&1 || true ;;
	*)
		echo "usage: $0 up|logs|down" >&2
		exit 2
		;;
esac
