// Package broker is the Kuetix message broker: ActiveMQ-Classic-style queues,
// topics, durable subscriptions, transactions, dead-lettering and redelivery,
// expressed as WSL workflows over a handful of tiny Go leaves.
//
// The workflows are embedded, so an application needs no files on disk. The
// package holds the machinery (regions, filters, consumers, store, maintenance,
// bootstrap); the HTTP API on top of it (route table, endpoints, startup) is
// the application's: see kqm. Layer them with domain.UnionFS, application first.
package broker

import "embed"

// WorkflowsFS holds workflows/broker/** (the broker's internals).
//
//go:embed workflows
var WorkflowsFS embed.FS

// WorkflowsFSPath is the root inside WorkflowsFS the engine should use.
const WorkflowsFSPath = "workflows"

