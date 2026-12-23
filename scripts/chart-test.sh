#!/usr/bin/env bash
# Lints the Helm chart and checks rendered manifests, including values the chart must refuse.
set -euo pipefail

chart=${1:-charts/packtrace}
fails=0

render() { helm template t "$chart" "$@"; }

has() {
	local name=$1 pattern=$2 out
	shift 2
	out=$(render "$@")
	if grep -Eq -- "$pattern" <<<"$out"; then echo "ok   $name"; else echo "FAIL $name: no /$pattern/"; fails=$((fails + 1)); fi
}

lacks() {
	local name=$1 pattern=$2 out
	shift 2
	out=$(render "$@")
	if grep -Eq -- "$pattern" <<<"$out"; then echo "FAIL $name: found /$pattern/"; fails=$((fails + 1)); else echo "ok   $name"; fi
}

refuses() {
	local name=$1 reason=$2 err
	shift 2
	if err=$(render "$@" 2>&1 >/dev/null); then
		echo "FAIL $name: rendered"
		fails=$((fails + 1))
	elif grep -Fq -- "$reason" <<<"$err"; then
		echo "ok   $name"
	else
		echo "FAIL $name: expected '$reason', got: $err"
		fails=$((fails + 1))
	fi
}

helm lint --strict "$chart"

has "single replica" '^  replicas: 1$'
has "recreate strategy" '^    type: Recreate$'
has "cluster ip service" '^  type: ClusterIP$'
has "new pvc by default" '^kind: PersistentVolumeClaim$'
has "pvc survives uninstall" 'helm.sh/resource-policy: keep'
lacks "ingress off by default" '^kind: Ingress$'
lacks "no image pull secrets by default" 'imagePullSecrets'
has "no token automount" '^      automountServiceAccountToken: false$'
has "numeric uid" '^ +runAsUser: 65532$'
has "numeric gid" '^ +runAsGroup: 65532$'
has "fs group" '^        fsGroup: 65532$'
has "non root" '^ +runAsNonRoot: true$'
has "read only root" '^ +readOnlyRootFilesystem: true$'
has "drop all capabilities" '^ +- ALL$'
has "seccomp runtime default" '^ +type: RuntimeDefault$'
has "data mount" '^ +mountPath: /data$'
has "owner-only data subdirectory" '"--data", "/data/packtrace"'
has "startup probe" '^ +startupProbe:$'
has "readiness probe" '^ +path: /readyz$'
has "liveness probe" '^ +livenessProbe:$'
has "resources" '^ +memory: 256Mi$'
has "image from appVersion" 'image: "ghcr.io/tamcore/packtrace:latest"'
has "image tag override" 'image: "ghcr.io/tamcore/packtrace:v9.9.9"' --set image.tag=v9.9.9
has "image digest" '@sha256:0{64}"' --set image.digest=sha256:0000000000000000000000000000000000000000000000000000000000000000
has "existing claim mounted" '^ +claimName: packtrace-data$' --set persistence.existingClaim=packtrace-data
lacks "existing claim skips pvc" '^kind: PersistentVolumeClaim$' --set persistence.existingClaim=packtrace-data
has "image pull secret" '^        - name: ghcr-pull$' --set 'imagePullSecrets[0].name=ghcr-pull'
has "ingress when enabled" '^kind: Ingress$' --set ingress.enabled=true
lacks "httproute off by default" '^kind: HTTPRoute$'
has "httproute when enabled" '^kind: HTTPRoute$' --set httpRoute.enabled=true --set 'httpRoute.parentRefs[0].name=gateway'
has "httproute hostname" '^ +- packtrace.example.test$' --set httpRoute.enabled=true --set 'httpRoute.parentRefs[0].name=gateway' --set 'httpRoute.hostnames[0]=packtrace.example.test'
has "httproute filter" '^ +- type: ExtensionRef$' --set httpRoute.enabled=true --set 'httpRoute.parentRefs[0].name=gateway' --set 'httpRoute.filters[0].type=ExtensionRef'

refuses "two replicas" /replicaCount --set replicaCount=2
refuses "zero replicas" /replicaCount --set replicaCount=0
refuses "root uid" /podSecurityContext/runAsUser --set podSecurityContext.runAsUser=0
refuses "named uid" /podSecurityContext/runAsUser --set-string podSecurityContext.runAsUser=nonroot
refuses "named container gid" /securityContext/runAsGroup --set-string securityContext.runAsGroup=nonroot
refuses "root allowed" /podSecurityContext/runAsNonRoot --set podSecurityContext.runAsNonRoot=false
refuses "writable root filesystem" /securityContext/readOnlyRootFilesystem --set securityContext.readOnlyRootFilesystem=false
refuses "privilege escalation" /securityContext/allowPrivilegeEscalation --set securityContext.allowPrivilegeEscalation=true
refuses "capabilities kept" /securityContext/capabilities/drop --set 'securityContext.capabilities.drop[0]=NET_RAW'
refuses "malformed digest" /image/digest --set image.digest=latest
refuses "unknown value" replicas --set replicas=2
refuses "httproute without parent" /httpRoute/parentRefs --set httpRoute.enabled=true

if ((fails)); then
	echo "$fails chart check(s) failed"
	exit 1
fi
echo "all chart checks passed"
