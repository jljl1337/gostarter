# gostarter

[![Go Reference](https://pkg.go.dev/badge/github.com/jljl1337/gostarter.svg)](https://pkg.go.dev/github.com/jljl1337/gostarter)

- Batteries included, offers cron jobs, backups and more.
- Configurable, either full on setup, or table only, or even build from scratch.
- Infrastructure independent, from one binary for each sidecar to one binary for
  the entire backend.
- Compatible with SQLite and PostgreSQL.

## What is gostarter?

gostarter is a package aiming to provide useful components to create an easy to
manage monolith backend server, while still being possible to configured to act
as just a API server or a sidecar application if you want to separate your
backend into numerous processes or servers.

## When not to use gostarter?

If you are building a backend with millions of concurrent users, avoid using
this package in production workflow without any thorough stress test.

When you are developing prototype or facing requirements that change very
frequently, as other options also provide interface for frontend to connect with
the backend. This package only provides handy utilities to serve a Restful API,
the frontend has to connect to the server by itself.

gostarter is very, very far from perfect, and is just a personal project with
very limited resources, so please be aware of the shortcomings before using it.
