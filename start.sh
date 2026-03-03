#!/bin/bash

# Start PocketBase server with custom handlers
# Usage: ./start.sh

cd "$(dirname "$0")"

# Start PocketBase in web server mode
# The collections in server/collections/ will be auto-imported
echo "Starting PocketBase server on http://localhost:8090"
echo "Admin UI: http://localhost:8090/_/"
echo "Press Ctrl+C to stop"

# Run PocketBase with serve command
go run main.go serve
