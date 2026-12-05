#!/bin/bash
curl -X POST https://mergecheck.amr.csproject.org/api/reviews \
     -H "Content-Type: application/json" \
     -d "{\"url\": \"https://github.com/$1/pull/$2\"}"
