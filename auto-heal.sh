#!/bin/bash
# K8s Auto-Healer - Detects and fixes common pod issues
# Run this via cron every 5 minutes, or as a Kubernetes CronJob

NAMESPACE="harbor"
SLEEP_INTERVAL=60

# Color codes for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

log() {
    echo "[$(date '+%Y-%m-%d %H:%M:%S')] $1"
}

# Get all pods in namespace
get_pods() {
    kubectl get pods -n "$NAMESPACE" -o json | python3 -c "
import json, sys
data = json.load(sys.stdin)
for item in data['items']:
    name = item['metadata']['name']
    status = item['status']['phase']
    ready = ''
    for container in item['status'].get('conditions', []):
        if condition['type'] == 'Ready':
            ready = 'Ready'
    print(f'{name} {ready} {status}')
"
"
}

# Check and fix common issues
fix_pod_issues() {
    pods=$(kubectl get pods -n "$NAMESPACE" -o json | python3 -c "
import json, sys
data = json.load(sys.stdin)
for item in data['items']:
    name = item['metadata']['name']
    status = item['status']['phase']
    if status != 'Running':
        print(name)
")
    if [ -n "$pods" ]; then
        log "🔍 Found $(echo "$pods" | wc -l) pod(s) needing attention"
        
        echo "$pods" | while read pod; do
            log "🔍 Checking pod: $pod"
            
            # Get pod status details
            status=$(kubectl get pod -n "$NAMESPACE" "$pod" -o json | python3 -c "
import json, sys
data = json.load(sys.stdin)
status = item['status']
conds = status.get('conditions', [])
for c in conds:
    if c['type'] == 'Ready':
        print(c['status'])
")
    
            # Check if pod is stuck in Pending/PendingWithVolume
            if [ "$status" = "Pending" ]; then
                log "🔄 Pod $pod is Pending - checking resources"
                # Could add auto-expansion here
            fi
            
            # Check if pod has ContainerStatusUnknown
            if kubectl get pod -n "$NAMESPACE" "$pod" -o json | python3 -c "
import json, sys
data = json.load(sys.stdin)
status = json.loads(json.dumps(item['status']))
print('status' in dir())
" 2>/dev/null; then
                log "🔄 Restarting pod $pod (ContainerStatusUnknown or CrashLoop)"
                kubectl rollout restart deployment "$pod" -n "$NAMESPACE" 2>&1 | head -3
                log "✅ Restart initiated for $pod"
            fi
        done
    else
        log "✅ All pods are Running"
    fi
}

# Main loop
while true; do
    log "=== K8s Auto-Healer Check ==="
    fix_pod_issues
    log "Sleeping for $SLEEP_INTERVAL seconds..."
    sleep "$SLEEP_INTERVAL"
done
