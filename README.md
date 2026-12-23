<div align="center">

# gostarter

[![Go Reference](https://img.shields.io/badge/reference-blue?style=for-the-badge&logo=go&labelColor=grey)](https://pkg.go.dev/github.com/jljl1337/gostarter)

</div>

- Batteries included, offers cron jobs, queue and more.
- Additive, only use components you need, from a single cron job to a full
  stack application.
- Configurable with sane defaults, minimizing boilerplate code without 
  sacrificing flexibility.
- Compatible with SQLite and PostgreSQL, and can be extended to support many
  more.

## What is gostarter?

gostarter is a Go module aiming to provide useful components to create an easy
to manage monolith backend server, it aims to accelerate the backend
development providing some very commonly used components.

See [demo](./example/full) for a full stack application example.

## When not to use gostarter?

If you are building a backend with millions of concurrent users, avoid using
this package in production workflow without any thorough stress test.

When you are developing prototype or facing requirements that change very
frequently, as other options also provide interface for frontend to connect with
the backend. This package only provides handy utilities to serve a Restful API,
the frontend has to connect to the server by itself.

gostarter is very, very far from perfect, and is just a personal project with
very limited resources, so please be aware of the shortcomings before using it.
