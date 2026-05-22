# Coframe Take Home Assignment Design

## Introduction and Design Philosiphy
As a startup Platform Engineer and SRE, I have two jobs:

- Enable the 0 to 1: an engineering team should be able to iterate fast, with minimal friction for testing and new service creation
- Survive the 1 to 2: allow the company to scale on demand one the product market fit has been found, and meaningful traffic hits the platform

The 1 to 2 is much harder than the 2 to N, and is arguably harder than the 0 to 1. The 1 to 2 is where every single point of failure, every hardcoded config, every bottleneck becomes a liability.

This codebase was designed with both in mind. We should be able to run this on a 16GB laptop for development, yet we should never have a single point of scaling in the architecture that would require a rewrite when we sign our first enterprise customer and our traffic 100x's overnight.

This project can be run on a Thinkpad t14s gen 2 16GB laptop with the wifi turned off (after first container build of course). Because of these hardware constraints, this repo can run on just about any macbook pro a developer has. Windows is not supported, but is possible to support with rancher desktop.

## Architecture

### k3s and k3d
For the compute platform for this project, I elected to use k3s and k3d. K3s is a stripped down, minimalist kubernetes that is designed to run either as a single node, or a cluster. It was originally intended to be run on edge devices, and has impressively small system requirements for the features it exposes, especially compared to vanilla k8s. K3d is a community project to make running k3s and docker on a laptop to be very simple for dev environment use cases.

Why did I chose this stack? Starting on k3s means that we have no true floor or ceiling on our cluster size. We can start small, running on our laptops with k3d, and a production single node k3s. As we scale, we can move to a multi node cluster or a cloud kubernetes product with a very manageable migration. If I had opted for Docker Compose as an initial platform, we would be limited on the upper end of our compute scalability without a major devops migration.

### VictoriaMetrics
I opted for the very industry standard prometheus metrics format, which will allow us to use vanilla prometheus, a large number of self hosted technologies, or almost any vendor observability solution. Many open source projects now come with prometheus metrics built in, including all of the technologies I've selected here. Postgres has a battle tested prometheus exporter. VictoriaMetrics was chosen as a lower footprint option, but can be easily changed out.

### PostgreSQL
Starting on Postgres means we can scale to multiple api server replicas without data issues, and scaling PostgreSQl with read replicas is a very well understood pattern in the SRE industry. Most startups will never truly outscale Postgres. At the same time, a k3d compute substrate lets us run it on our laptops with ease.

### Caddy Proxy & Static Assets
Caddy was chosen as a light weight proxy for three roles
1. Serving static assets without binding it to our api code
2. Proxying our services for easier management (and avoiding CORS issues)
3. (Not yet implemented) SSL termination using LetsEncrypt

Caddy exposes prometheus metrics which give us good insight to our http traffic, and can be configured for OTel tracing as well.

### Redpanda
Redpanda was chosen as our message broker for our event stream. Redpanda is a C++ reimplementation of Kafka, offering better performance, and making it easier to run a single node. Redpanda can scale to 100k+ records per second easily, while still running it on our laptop k3d setup.

Just as important as technical scalability, Redpanda offers us architectural scalability. Since Redpanda is a persistent pub sub message log (rather than a queue), multiple services can read off of the same queue without consuming each other's data. As a result, preforming refactors such as separating realtime analytics, realtime webhooks, and offline warehousing into separate processes becomes much easier.

### Python FastAPI
This api was vibe coded according to spec, within the PostgreSQL and Redpanda desisions. I did not spend too much time on the internals of this service, as the intent of the excercise with the broader architecture. The FastAPI is api is pretty simple, just receiving an event from the events endpoint, then publishing it to redpanda.

### Go Worker with DuckDB
The go worker was designed to consume json messages off of the redpanda topic, and warehouse the raw events before computing aggregates over a window. DuckDB was chosen as the analytics store here. DuckDB is an embedded columnar SQL analytics datastore, similar to Sqlite but optimized for analytics instead of transactional workloads. DuckDB is rapidly becoming industry standard for single node data engineering, and has a DuckDB/Iceberg lakehouse implmentation known as DuckLake. This allows us to move the backing data lake store to S3 and Iceberg, and plug in to the rest of the data engineering world. This, again, should allow for all of the scalability a startup would need within its lifetime.