// Package migrations embeds the relay's numbered SQL migrations. Add a new
// NNNN_name.sql file for every schema change; never edit an applied one.
//
// This package must not import any other MSG package.
package migrations
