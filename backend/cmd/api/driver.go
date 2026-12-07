package main

// Registers the "pgx" database/sql driver. Kept in its own file so every
// internal package builds on the standard library alone.
import _ "github.com/jackc/pgx/v5/stdlib"
