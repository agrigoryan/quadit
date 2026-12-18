// Package system is what a runner needs of the system and does its own
// way on each: process groups (job objects on Windows), a launch held
// until its record is written, stopping a group a signal at a time,
// knowing a process by its kernel start, a folder's identity, file locks,
// the runner's files written whole and read again while busy, and
// variables' names as the system compares them.
package system
