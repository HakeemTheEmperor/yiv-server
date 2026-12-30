// Package service holds business rules and transaction orchestration. Each
// service declares a narrow Store interface listing only the methods it uses,
// enforces ownership, and wraps compound writes in one tx (decisions/0009).
// Implemented from step p-101 onward.
package service
