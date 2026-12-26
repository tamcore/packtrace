# Packtrace Helm chart

Runs one Packtrace pod with a read-only root filesystem and a persistent SQLite volume, or with an existing PostgreSQL server.

**Set the first admin before the service can be reached**, see [Accounts](#accounts). Everybody who reaches the service can also upload a file for a [public report](../../docs/public-reports.md). The chart creates a ClusterIP Service only. Ingress and the Gateway API HTTPRoute are disabled by default. Expose the app only behind an endpoint that terminates TLS.

## Install

Each application release `vX.Y.Z` publishes chart version `X.Y.Z` with appVersion `vX.Y.Z`. The default image is `ghcr.io/tamcore/packtrace:vX.Y.Z`.

```sh
helm install packtrace oci://ghcr.io/tamcore/charts/packtrace --version X.Y.Z \
  --namespace packtrace --create-namespace
kubectl -n packtrace port-forward svc/packtrace 8080:8080
```

For private GHCR packages, run `helm registry login ghcr.io` before the install, then create a pull secret and set `imagePullSecrets[0].name`. The chart in this repository has version `0.0.0-dev` and uses the `latest` image. Set `image.tag` or `image.digest` when you install from source.

| Value | Default | Notes |
| --- | --- | --- |
| `replicaCount` | `1` | Uploads that wait for a decision and rate limits exist once per process, and SQLite allows one writer. The schema refuses other values, also with PostgreSQL. It cannot stop `kubectl scale` or an autoscaler. Do not scale the Deployment. |
| `image.tag`, `image.digest` | appVersion, empty | A digest takes precedence over the tag. |
| `imagePullSecrets` | `[]` | List of `{name: ...}`. |
| `persistence.existingClaim` | empty | Reuse a claim. When empty, the chart creates a 1Gi claim. Never share a claim between releases. |
| `persistence.accessModes` | `[ReadWriteOnce]` | Only `ReadWriteOnce` and `ReadWriteOncePod` are allowed. `ReadWriteOncePod` also blocks a second pod on the same node, if the storage driver supports it. |
| `persistence.storageClassName`, `size` | cluster default, `1Gi` | Avoid network filesystems for SQLite. Use encrypted storage. |
| `postgresql.existingSecret`, `key` | empty, `url` | Secret with a PostgreSQL connection string. See [PostgreSQL](#postgresql). |
| `resources` | 50m/64Mi requests, 384Mi memory limit | Room for the [largest simultaneous uploads](../../docs/deployment.md#memory-and-simultaneous-uploads). With a lower limit, large uploads can end the process. Commands in the running pod, such as `packtrace backup`, share this limit. Run them at a quiet time or set 512Mi, see [memory of commands](../../docs/operations.md#memory-of-commands-beside-the-server). |
| `goMemoryLimit` | `300MiB` | `GOMEMLIMIT` of the Go runtime, in the units of Go (`MiB`, not `Mi`). Change it together with `resources.limits.memory` and keep it at no more than about 80 % of it. Empty leaves it out. |
| `startupProbe`, `readinessProbe`, `livenessProbe` | `/healthz`, `/readyz`, `/healthz` | `/readyz` returns 503 when a save would fail, for example on a full volume. Kubernetes then stops routing traffic but does not restart the pod. `/healthz` only shows that the process responds. |
| `admin.username` | `admin` | Username of the first admin. Set only together with one of the next two. |
| `admin.generateSecret` | `false` | Creates the Secret `<fullname>-admin` with a random password for the first admin. |
| `admin.existingSecret`, `key` | empty, `password` | Your own Secret with the password. The schema refuses it together with `generateSecret`. |
| `secureCookies` | `false` | Pass `--secure-cookies`. Enable when TLS terminates at the ingress or gateway. |
| `passkeyOrigin` | empty | Public address for [passkeys](../../docs/passkeys.md), for example `https://packtrace.example.test`. Empty turns them off. All cookies are then `Secure`, also without `secureCookies`. |
| `ingress.enabled` | `false` | See below. |
| `httpRoute.enabled` | `false` | Gateway API route. Needs `httpRoute.parentRefs`. See below. |

The pod runs as UID/GID 65532 with `runAsNonRoot`, all capabilities dropped, no privilege escalation, the RuntimeDefault seccomp profile and no service account token. The schema refuses values that weaken these settings, for example `privileged`, added capabilities, unknown security keys or a removed or `Unconfined` seccomp profile. `fsGroup: 65532` makes the volume writable. The app keeps its data in `/data/packtrace`, which it creates with mode 0700. The database files have mode 0600. If the pod cannot write the volume, it exits with `cannot open state directory` and stays in CrashLoopBackOff. The chart uses the Recreate strategy, so the old pod stops before the new pod opens the database. Helm keeps the created claim on `helm uninstall`. Delete it manually to remove the data.

## Authenticated TLS endpoint

This example uses ingress-nginx, cert-manager and an existing oauth2-proxy at `auth.example.test`. Use any proxy that rejects requests without authentication.

```yaml
ingress:
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    nginx.ingress.kubernetes.io/auth-url: "https://auth.example.test/oauth2/auth"
    nginx.ingress.kubernetes.io/auth-signin: "https://auth.example.test/oauth2/start?rd=$scheme://$host$escaped_request_uri"
    nginx.ingress.kubernetes.io/force-ssl-redirect: "true"
    nginx.ingress.kubernetes.io/proxy-body-size: 17m
  hosts:
    - host: packtrace.example.test
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: packtrace-tls
      hosts: [packtrace.example.test]
```

### Gateway API

The chart can create an HTTPRoute instead of an Ingress. Attach it to an HTTPS listener and add the filter your Gateway implementation uses for authentication. This example uses NGINX Gateway Fabric and an existing `AuthenticationFilter` named `packtrace-auth` in the release namespace. The schema refuses an enabled route without `parentRefs`.

```yaml
httpRoute:
  enabled: true
  parentRefs:
    - name: gateway
      namespace: gateway-system
      sectionName: https
  hostnames:
    - packtrace.example.test
  filters:
    - type: ExtensionRef
      extensionRef:
        group: gateway.nginx.org
        kind: AuthenticationFilter
        name: packtrace-auth
```

The Gateway listener must allow routes from the release namespace. If it attaches only the HTTPS listener, plain HTTP never reaches the app.

Allow request bodies of at least 17 MiB. Packtrace accepts uploads up to 16 MiB, but ingress-nginx and NGINX Gateway Fabric stop at 1 MiB by default and answer 413 before the request reaches the app. Use the `proxy-body-size` annotation above, or `body.maxSize` in a `ClientSettingsPolicy` for NGINX Gateway Fabric.

Keep the original Host header. ingress-nginx does this by default. Behind TLS at the ingress or gateway, set `secureCookies: true` so that the browser sends the session cookie over HTTPS only.

## Accounts

People sign in with an account. Read [Accounts](../../docs/accounts.md) first.

**Set the first admin before the service can be reached.** Without one of the two Secrets, the username and the password are both `admin`, and everyone who reaches the server can take it over. If the database already has reports but no account, the pod does not start without a Secret.

```sh
helm upgrade --install packtrace oci://ghcr.io/tamcore/charts/packtrace --version X.Y.Z \
  --namespace packtrace --reset-then-reuse-values --set admin.generateSecret=true
kubectl -n packtrace get secret packtrace-admin -o jsonpath='{.data.password}' | base64 -d
```

- **Only the first start uses the Secret.** A changed Secret never changes the account. After a change of the password in the app, the Secret holds an old value.
- **Your own Secret** needs a password of 12 to 128 characters. Otherwise the first start fails, and the log names the variables:

  ```sh
  kubectl -n packtrace create secret generic my-admin --from-file=password=./password
  helm upgrade packtrace ... --set admin.existingSecret=my-admin
  ```

- **GitOps and `helm template`:** the chart finds the generated password with `lookup`, which needs access to the cluster. Tools that render without it create another random value each time, and the Secret then shows a password that does not work. Use `admin.existingSecret` there.
- **Uninstall:** the generated Secret stays, like the claim. A new release with the same name and namespace finds both. Delete both to remove all data. If you delete only the Secret, its new password does not fit the account, and you need the [recovery](../../docs/accounts.md#lost-access).
- **After the first sign-in** you can turn `admin.generateSecret` off and then delete the Secret. Turn it off first, or the pod cannot start without its Secret.
- Everyone who can read Secrets in the namespace can read the password. Helm also stores a generated value in its release data, but not the content of your own Secret.

## PostgreSQL

The chart installs no database. It takes the connection string from an existing Secret, never from the values. Read [PostgreSQL](../../docs/postgresql.md) for the encryption modes and the limits.

```sh
kubectl -n packtrace create secret generic packtrace-db --from-file=url=./url --from-file=ca.crt=./ca.crt
helm upgrade packtrace oci://ghcr.io/tamcore/charts/packtrace --version X.Y.Z --reset-then-reuse-values \
  --set postgresql.existingSecret=packtrace-db
```

`--reset-then-reuse-values` keeps your values and takes the new defaults of the chart. `--reuse-values` keeps the defaults of the old chart. The chart also works with these: without `postgresql` it uses SQLite, and without `postgresql.key` it uses `url`.

The file `url` contains one line:

```text
postgres://packtrace:PASSWORD@db.example.test/packtrace?sslmode=verify-full&sslrootcert=/etc/packtrace/postgresql/ca.crt
```

The chart mounts all keys of the Secret read-only in `/etc/packtrace/postgresql`. `postgresql.key` selects the key with the connection string. The pod then has no data volume and the chart creates no claim. `persistence` has no effect. Helm keeps a claim that an earlier release created. The app reads the Secret only at the start, so restart the Deployment after a change.

To move an existing history, scale the Deployment to 0, make a backup as described below and run this pod before `helm upgrade`. It does a dry run. Read its log, delete the pod, add `--yes` to `args` and run it again. Then upgrade the release.

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: packtrace-copy
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    fsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: copy
      image: ghcr.io/tamcore/packtrace:vX.Y.Z
      args: [copy-to-postgres, --data, /data/packtrace]
      env:
        - name: PACKTRACE_DATABASE_URL_FILE
          value: /etc/packtrace/postgresql/url
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: [ALL]
      volumeMounts:
        - {name: data, mountPath: /data}
        - {name: tmp, mountPath: /tmp}
        - {name: postgresql, mountPath: /etc/packtrace/postgresql, readOnly: true}
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: packtrace
    - name: tmp
      emptyDir: {}
    - name: postgresql
      secret:
        secretName: packtrace-db
        defaultMode: 0440
```

To go back, remove `postgresql.existingSecret`. The pod uses the claim again, without the changes made in PostgreSQL.

## Backup and restore

This section applies to SQLite. For PostgreSQL see [Backup and restore](../../docs/postgresql.md#backup-and-restore).


The database runs in WAL mode. Committed data can be in `packtrace.db-wal` and not yet in `packtrace.db`. Stop the app and copy the whole `/data/packtrace` directory. Never copy only `packtrace.db` from a running pod. The examples use the release name `packtrace`.

Save this helper pod as `packtrace-shell.yaml`. It mounts the claim as the same user.

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: packtrace-shell
spec:
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    fsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: shell
      image: busybox:1.37
      command: [sleep, "3600"]
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: [ALL]
      volumeMounts:
        - name: data
          mountPath: /data
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: packtrace
```

Back up:

```sh
kubectl -n packtrace scale deploy/packtrace --replicas=0
kubectl -n packtrace wait --for=delete pod -l app.kubernetes.io/instance=packtrace --timeout=120s
kubectl -n packtrace apply -f packtrace-shell.yaml
kubectl -n packtrace wait --for=condition=Ready pod/packtrace-shell
kubectl -n packtrace exec packtrace-shell -- tar -C /data -cf - packtrace > packtrace-backup.tar
kubectl -n packtrace delete pod packtrace-shell
kubectl -n packtrace scale deploy/packtrace --replicas=1
```

Restore with the same steps, but replace the `tar -c` line with:

```sh
kubectl -n packtrace exec packtrace-shell -- rm -rf /data/packtrace
kubectl -n packtrace exec -i packtrace-shell -- tar -C /data -xf - < packtrace-backup.tar
```

**The release with schema 11 needs a new database.** A pod with old reports does not start and changes nothing. Before the upgrade, make a backup with the running release, and keep its claim: set `persistence.existingClaim` to a new, empty claim. See [Start with a new database](../../docs/operations.md#start-with-a-new-database).

**The release with schema 12 needs more time at its first start** if the database has many large reports, see [Upgrade to schema 12](../../docs/operations.md#upgrade-to-schema-12). The default `startupProbe` allows 60 seconds. Then Kubernetes stops the pod, and the upgrade starts again. For more than about 300 recordings with hundreds of intervals, set a higher `startupProbe.failureThreshold` for this upgrade.

For a verified snapshot without downtime, run `packtrace backup` as described in [Operator data lifecycle](../../docs/operations.md). In the pod, every command needs `--data /data/packtrace`, for example `kubectl exec deploy/packtrace -- packtrace backup --data /data/packtrace --out /data/backup.db`. The archive contains original inputs, which can include coordinates, identifiers and timestamps. Encrypt it and restrict access. The app refuses a database from a newer schema version, so restore into the same or a newer release.

## Tests

`helm lint --strict charts/packtrace` and `helm unittest charts/packtrace` ([helm-unittest](https://github.com/helm-unittest/helm-unittest)) check the chart. The suites in `tests/` render it with valid values and assert that the schema refuses invalid ones. CI runs both on every pull request. Only the release workflow publishes the chart, after GoReleaser has pushed the image for the same tag.
