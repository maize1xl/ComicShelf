//go:build !windows

package main

func serverRoots() ([]string, error) { return []string{"/"}, nil }
