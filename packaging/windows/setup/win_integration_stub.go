//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	uninstallerBinaryName = "Uninstall Retrorb.exe"
	installRecordFilename = ".retrorb-install.json"
)

func styleFramelessWindow(uintptr, int, int)                            {}
func showWindow(uintptr)                                               {}
func beginWindowDrag(uintptr)                                          {}
func minimizeWindow(uintptr)                                           {}
func pickFolderDialog(uintptr, string) (string, error)                 { return "", errors.New("windows only") }
func detectSystemLocale() string                                       { return "en" }
func defaultInstallDir() string                                        { return filepath.Join(os.TempDir(), "Retrorb") }
func defaultUserDataDirs() []string                                    { return nil }
func waitForProcessExit(int, time.Duration)                            {}
func stopProcessesInDir(string)                                        {}
func desktopShortcutPath() string                                      { return "" }
func startMenuShortcutPath() string                                    { return "" }
func createShortcut(string, string, string, string, string) error      { return nil }
func readExistingInstall() (string, string)                            { return "", "" }
func registerUninstallEntry(string, string, string, uint32) error    { return nil }
func removeUninstallEntry() error                                      { return nil }
func launchRetrorb(string) error                                       { return nil }
func scheduleSelfDelete(string, string)                                {}
