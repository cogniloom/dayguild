#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
dest=${1:?Supply an empty output directory}
mkdir -p "$dest"
gzip -dc vendor/sqlcipher/sqlite3.c.gz > "$dest/sqlite3.c"
gzip -dc vendor/sqlcipher/sqlite3.h.gz > "$dest/sqlite3.h"
cd "$dest"
cc -O2 -fPIC -DSQLITE_HAS_CODEC -DSQLITE_TEMP_STORE=2 -DSQLITE_THREADSAFE=1 \
    -DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_RTREE -DSQLITE_ENABLE_COLUMN_METADATA \
    -DSQLITE_OMIT_LOAD_EXTENSION -c sqlite3.c -o sqlite3.o
ar rcs libsqlite3.a sqlite3.o
