// Package cleanup is `machine-tools worktrees`: every worktree of every
// clone under a root, classed gone, keep, safe or ask, and the removal of
// the safe ones (--auto) or of the ones a person chose (--remove TOKEN).
//
// internal/worktrees decides whether work is finished; this package only
// narrows its answer. It never deletes a branch, never runs `git worktree
// prune` and has no --force.
package cleanup
