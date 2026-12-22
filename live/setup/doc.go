// Package setup installs live control with an agent as the guide: it detects
// what exists, turns the user's answers into a plan and applies it. The agent
// decides when to apply, as for any tool that changes files. It never sees a
// credential: the user saves passwords and keys in files, and the companion
// token stays in files the agent is told not to read.
package setup
