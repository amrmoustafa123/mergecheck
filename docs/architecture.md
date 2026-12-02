# MergeCheck Architecture

MergeCheck evaluates pull requests in four stages:
1. Fetch PR metadata and unified diff from GitHub.
2. Run built-in static analysis (and optional external scanners).
3. Execute repository tests inside an isolated sandbox with CPU/memory limits.
4. Synthesize findings and test telemetry with Gemini AI into an APPROVE or BLOCK verdict.
