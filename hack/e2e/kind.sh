#!/usr/bin/env bash
# Installs ExternalDNS with the webhook sidecar into a kind cluster and checks
# that a Service's hostname appears in PowerDNS and disappears again.
# Needs the environment written by hack/e2e/up.sh, with Poweradmin reachable
# from the cluster at POWERADMIN_CLUSTER_URL, the image loaded into the
# cluster, kubectl, helm and dig.
set -euo pipefail

: "${POWERADMIN_CLUSTER_URL:?URL of Poweradmin as seen from the cluster}"
: "${POWERADMIN_API_KEY:?}" "${POWERADMIN_ZONE:?}" "${POWERADMIN_DNS_SERVER:?}"
IMAGE="${IMAGE:-ghcr.io/contentways/external-dns-poweradmin-webhook}"
TAG="${TAG:-dev}"
CHART="${CHART:-deploy/charts/external-dns-poweradmin-webhook}"
NS=external-dns
HOST="svc.$POWERADMIN_ZONE"
dns_host="${POWERADMIN_DNS_SERVER%:*}"
dns_port="${POWERADMIN_DNS_SERVER##*:}"

logs() {
  kubectl -n "$NS" get pods -o wide || true
  kubectl -n "$NS" logs deploy/external-dns -c webhook --tail=50 || true
  kubectl -n "$NS" logs deploy/external-dns -c external-dns --tail=50 || true
}
resolve() {
  dig +short -p "$dns_port" @"$dns_host" A "$HOST"
}

wait_for() {
  local want="$1"
  for _ in $(seq 1 60); do
    if [ "$(resolve)" = "$want" ]; then
      return 0
    fi
    sleep 2
  done
  echo "$HOST resolves to '$(resolve)', expected '$want'" >&2
  return 1
}

kubectl create namespace "$NS" --dry-run=client -o yaml | kubectl apply -f -
kubectl -n "$NS" create secret generic poweradmin-api-key --from-literal=api-key="$POWERADMIN_API_KEY" \
  --dry-run=client -o yaml | kubectl apply -f -

overrides="$(mktemp)"
trap 'status=$?; rm -f "$overrides"; [ $status -eq 0 ] || logs; exit $status' EXIT
cat > "$overrides" <<YAML
external-dns:
  provider:
    webhook:
      image:
        repository: $IMAGE
        tag: $TAG
        pullPolicy: Never
      env:
        - name: POWERADMIN_URL
          value: $POWERADMIN_CLUSTER_URL
        - name: POWERADMIN_API_KEY
          valueFrom:
            secretKeyRef:
              name: poweradmin-api-key
              key: api-key
        - name: DOMAIN_FILTER
          value: $POWERADMIN_ZONE
        - name: DRY_RUN
          value: "false"
        - name: LOG_LEVEL
          value: debug
  domainFilters:
    - $POWERADMIN_ZONE
  policy: sync
  txtOwnerId: e2e
  interval: 5s
  extraArgs:
    - --publish-internal-services
YAML

if [ -d "$CHART" ]; then
  make chart-deps CHART="$CHART"
fi
helm upgrade --install external-dns "$CHART" --namespace "$NS" -f "$overrides" \
  --wait --timeout 3m

kubectl -n default apply -f - <<YAML
apiVersion: v1
kind: Service
metadata:
  name: e2e
  annotations:
    external-dns.kubernetes.io/hostname: $HOST
spec:
  type: ClusterIP
  ports:
    - port: 80
YAML
ip="$(kubectl -n default get service e2e -o jsonpath='{.spec.clusterIP}')"
wait_for "$ip"
echo "$HOST -> $ip"

kubectl -n default delete service e2e
wait_for ""
echo "$HOST removed"
