---
title: Running Diki Reporting Service Locally
description: Learn how to run the diki-reporting-service as a local process
---

# Running Diki Reporting Service Locally

The diki-reporting-service can be started as a local process, without a Gardener setup:

```bash
make run-reporting-service
```

The make target generates a self-signed TLS certificate for `localhost` into `dev/diki-reporting-service` (ignored by git) and starts the service with [`example/diki-reporting-service-config.yaml`](../../example/diki-reporting-service-config.yaml). To regenerate the certificate, delete the `dev/diki-reporting-service` directory.

The service listens on:

- port `8443` for the API (TLS)
- port `8080` for `/healthz` and `/readyz`

Check that it is running:

```bash
curl http://127.0.0.1:8080/healthz
curl "http://127.0.0.1:8080/readyz?verbose"
curl --cacert dev/diki-reporting-service/cert.pem https://127.0.0.1:8443/
```
