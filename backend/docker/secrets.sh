#!/bin/sh
# The install's secrets, for docker-compose.yml: so that a first start needs
# none of them in .env.
#
# It is part of the backend images (/usr/local/lib/amberglow/secrets.sh). The
# setup service copies it into the secrets volume, where the services that run
# other images (Postgres, Qdrant) find it: docker-compose.yml needs no file
# beside it.
#
#   secrets.sh init               generate whichever are missing (the setup
#                                 service), and say how to sign in
#   secrets.sh run ROLE -- CMD... start CMD with ROLE's secrets in its
#                                 environment (api, worker, postgres, qdrant)
#
# A value set in .env always wins; a generated one fills in only what is
# empty. Generated values live in the secrets volume, one file each, and stay
# the same across restarts: the database was created with them.
set -eu

DIR=/run/amberglow-secrets

# fill VAR NAME: unless VAR is already set, set and export it to the generated
# value NAME, read with shell builtins only (the images this runs in differ in
# what else they have). A missing value stops the start.
fill() {
	eval "cur=\${$1:-}"
	if [ -z "$cur" ]; then
		v=
		if [ -r "$DIR/$2" ]; then
			IFS= read -r v <"$DIR/$2" || true
		fi
		if [ -z "$v" ]; then
			echo "secrets.sh: no generated $2: the setup service has not run" >&2
			exit 1
		fi
		eval "$1=\$v"
	fi
	export "$1"
}

# fill_optional VAR NAME: as fill, but a missing generated value leaves VAR
# unset instead of stopping the start, for a secret added after the install
# was set up whose absence the app tolerates (it logs a warning).
fill_optional() {
	eval "cur=\${$1:-}"
	if [ -z "$cur" ] && [ -r "$DIR/$2" ]; then
		v=
		IFS= read -r v <"$DIR/$2" || true
		if [ -n "$v" ]; then
			eval "$1=\$v"
			export "$1"
		fi
	fi
}

# The password is generated only for single-user sign-in: not with a password
# file, nor with OIDC, which replaces the password.
wants_password() {
	[ -z "${AMBERGLOW_PASSWORD:-}" ] && [ -z "${AMBERGLOW_PASSWORD_FILE:-}" ] && [ -z "${OIDC_ISSUER:-}" ]
}

init() {
	umask 077
	for spec in postgres_password:16 qdrant_api_key:16 jwt_secret:32 worker_internal_token:32 password:8; do
		name=${spec%%:*}
		bytes=${spec#*:}
		if [ ! -s "$DIR/$name" ]; then
			head -c "$bytes" /dev/urandom | od -An -tx1 | tr -d ' \n' >"$DIR/$name.tmp"
			mv "$DIR/$name.tmp" "$DIR/$name"
		fi
	done
	# This script, for the services whose images don't have it.
	cp "$0" "$DIR/secrets.sh.tmp"
	mv "$DIR/secrets.sh.tmp" "$DIR/secrets.sh"
	# Owned by the app's user (the API and the worker run as it); Postgres and
	# Qdrant read them as root before they start.
	chown 10001:10001 "$DIR" "$DIR"/*
	chmod 0700 "$DIR"
	chmod 0400 "$DIR"/*
	if wants_password; then
		fill AMBERGLOW_PASSWORD password
		echo "Sign in at your Amberglow address with the password: $AMBERGLOW_PASSWORD"
	fi
}

run() {
	role=$1
	shift
	[ "${1:-}" = "--" ] && shift
	case $role in
	api | worker)
		fill POSTGRES_PASSWORD postgres_password
		fill QDRANT_API_KEY qdrant_api_key
		POSTGRES_URL="postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@postgres:5432/${POSTGRES_DB}?sslmode=disable"
		export POSTGRES_URL
		unset POSTGRES_PASSWORD
		# The API's calls to the worker's internal endpoints carry it, and
		# the worker checks it (backend/workerauth).
		fill_optional WORKER_INTERNAL_TOKEN worker_internal_token
		if [ "$role" = api ]; then
			fill JWT_SECRET jwt_secret
			if wants_password; then
				fill AMBERGLOW_PASSWORD password
			fi
		fi
		;;
	postgres)
		fill POSTGRES_PASSWORD postgres_password
		;;
	qdrant)
		fill QDRANT_API_KEY qdrant_api_key
		QDRANT__SERVICE__API_KEY=$QDRANT_API_KEY
		export QDRANT__SERVICE__API_KEY
		unset QDRANT_API_KEY
		;;
	*)
		echo "secrets.sh: unknown role $role" >&2
		exit 2
		;;
	esac
	exec "$@"
}

case ${1:-} in
init) init ;;
run)
	shift
	run "$@"
	;;
*)
	echo "usage: secrets.sh init | run ROLE -- CMD..." >&2
	exit 2
	;;
esac
