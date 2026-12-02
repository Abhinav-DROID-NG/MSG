// Package sqlite is MSG's thin wrapper around the pure-Go modernc.org/sqlite
// driver. It is the only package in the module that imports the driver.
//
// It provides:
//   - Open, which returns a Pair: one writer connection and a read-only pool,
//     both configured with hardened pragmas that are read back after opening;
//   - WithTx, which always commits or rolls back (also on panic);
//   - Error and its classifiers (IsUnique, IsConstraint, IsBusy), so callers
//     never need to import the driver;
//   - Migrate, which applies embedded NNNN_name.sql files in order.
//
// This package must not import any other MSG package.
package sqlite
