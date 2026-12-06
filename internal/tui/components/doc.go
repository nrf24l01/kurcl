// Package components contains pure, bounded terminal view models shared by
// every Kurcl TUI page: panels, headers, status pills, tables, dialogs,
// feedback states, footers and text-safety helpers.
//
// Components never perform I/O, start timers/goroutines, or own application
// state. They render exactly the dimensions supplied by layout and theme; root
// and pages own focus, scroll offsets, RPC and animation state.
package components
