#!/bin/bash
# Check formatting
UNFORMATTED=$(gofmt -l .)
if [ -n "$UNFORMATTED" ]; then
    echo "Unformatted files found:"
    echo "$UNFORMATTED"
    exit 1
fi

# Run tests
go test ./...
if [ $? -ne 0 ]; then
    echo "Tests failed!"
    exit 1
fi

echo "All checks passed."
