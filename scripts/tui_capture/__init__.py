"""Kurcl TUI capture toolchain.

This package records a real Bubble Tea process running in a real Linux PTY,
emulates the terminal with pyte, and renders the resulting cell grid to PNG and
SVG with a real monospace font.  It is tooling only: it never imports product
packages and it never synthesizes a UI screenshot.
"""

__version__ = "0.1.0"
SCHEMA_VERSION = "tui-capture/v1"
CELLS_SCHEMA = "tui-capture/cells/v1"
