#!/bin/bash
set -e

echo "Applying PostgreSQL migrations from /docker-entrypoint-initdb.d/migrations..."
for f in $(ls /docker-entrypoint-initdb.d/migrations/*.up.sql | sort -V); do
    echo "Running migration: $f"
    psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" -f "$f"
done
echo "All migrations applied successfully."
