package app

import "testing"

// Only a system with GTK 4.14 of the app's own architecture is offered the
// Cloudy that needs it.
func TestGTK4ForUpdates(t *testing.T) {
	const libs = "1423 libs found in cache `/etc/ld.so.cache'\n" +
		"\tlibgtk-4.so.1 (libc6) => /lib/i386-linux-gnu/libgtk-4.so.1\n" +
		"\tlibgtk-4.so.1 (libc6,x86-64) => /lib/x86_64-linux-gnu/libgtk-4.so.1\n" +
		"\tlibgtk-3.so.0 (libc6,x86-64) => /lib/x86_64-linux-gnu/libgtk-3.so.0\n"
	for arch, want := range map[string]string{
		"amd64": "/lib/x86_64-linux-gnu/libgtk-4.so.1",
		"arm64": "",
		"386":   "",
	} {
		if got := gtk4Library(libs, arch); got != want {
			t.Errorf("GTK 4 for %s is %q, want %q", arch, got, want)
		}
	}
	const arm = "\tlibgtk-4.so.1 (libc6,AArch64) => /usr/lib64/libgtk-4.so.1\n"
	if got := gtk4Library(arm, "arm64"); got != "/usr/lib64/libgtk-4.so.1" {
		t.Errorf("GTK 4 for arm64 is %q", got)
	}
	for file, want := range map[string]bool{
		"/lib/x86_64-linux-gnu/libgtk-4.so.1.1400.2": true,  // Ubuntu 24.04
		"/lib/x86_64-linux-gnu/libgtk-4.so.1.1800.6": true,  // Debian 13
		"/lib/x86_64-linux-gnu/libgtk-4.so.1.600.9":  false, // Ubuntu 22.04
		"/lib/x86_64-linux-gnu/libgtk-4.so.1.800.3":  false, // Debian 12
		"/usr/lib64/libgtk-4.so.1.1307.0":            false, // 4.13.7
		"/usr/lib/libgtk-4.so.1":                     false,
		"":                                           false,
	} {
		if gtk414(file) != want {
			t.Errorf("GTK 4.14 in %q: want %v", file, want)
		}
	}
}
