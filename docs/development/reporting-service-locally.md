---
title: Running Diki Reporting Service Locally
description: Learn how to run the diki-reporting-service as a local process
---

# Running Diki Reporting Service Locally

The diki-reporting-service can be started as a local process, without a Gardener setup:

```bash
make run-reporting-service
```

The make target generates a self-signed TLS certificate for `localhost` into `dev/diki-reporting-service` (ignored by git), and starts the service with [`example/diki-reporting-service-config.yaml`](../../example/diki-reporting-service-config.yaml). An existing certificate is kept. To regenerate it, delete `cert.pem` and `key.pem`.

If the object store credentials file `dev/diki-reporting-service/s3-credentials` does not exist, the make target creates it with placeholder static credentials. Replace them with real ones to use an object store, see [Object Store](#object-store). The service validates the file at startup but does not connect to the object store yet.

The service listens on:

- port `8443` for the API (TLS)
- port `8080` for `/healthz` and `/readyz`

Check that it is running:

```bash
curl http://127.0.0.1:8080/healthz
curl "http://127.0.0.1:8080/readyz?verbose"
curl --cacert dev/diki-reporting-service/cert.pem https://127.0.0.1:8443/
```

## Object Store

The object store is configured in `objectStore.s3`. When running locally, `credentialsFile` is `dev/diki-reporting-service/s3-credentials`, as set in [`example/diki-reporting-service-config.yaml`](../../example/diki-reporting-service-config.yaml). It points to an [AWS shared config file](https://docs.aws.amazon.com/sdkref/latest/guide/file-format.html), whose `[default]` profile must contain either static credentials:

```ini
[default]
aws_access_key_id = <access-key-id>
aws_secret_access_key = <secret-access-key>
```

or a role ARN and a web identity token file (absolute path):

```ini
[default]
role_arn = arn:aws:iam::<account-id>:role/<role-name>
web_identity_token_file = /absolute/path/to/token
```
