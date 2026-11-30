package agent

import "testing"

func TestCheckCommand(t *testing.T) {
	blocked := []string{
		"sudo -n true",
		"/usr/bin/sudo id",
		"sudoedit /etc/hosts",
		"shutdown -h now",
		"shutdown.exe /s",
		"reboot",
		"poweroff",
		"halt",
		"echo hi; sudo id",
		"echo hi && shutdown -h now",
		"echo hi || reboot",
		"FOO=bar sudo id",
		"bash -lc 'sudo id'",
		"bash --command=sudo id",
		"sh -c \"poweroff\"",
		"systemctl reboot",
		"systemctl isolate reboot.target",
		"init 0",
		"telinit 6",
		"nice -n 5 sudo id",
		"env FOO=bar sudo id",
		"busybox reboot",
		"powershell -c Stop-Computer",
		"cmd /C \"shutdown /s\"",
		"echo hi\nsudo id",
	}
	for _, cmd := range blocked {
		if err := CheckCommand(cmd); err == nil {
			t.Errorf("allowed %q", cmd)
		}
	}
	allowed := []string{
		"echo fleet-e2e-marker",
		"echo sudo",
		"echo hi && echo there",
		"systemctl status ssh",
		"init 5",
		"bash -lc 'echo hi'",
		"git status",
		"nice -n 5 echo hi",
	}
	for _, cmd := range allowed {
		if err := CheckCommand(cmd); err != nil {
			t.Errorf("%q: %v", cmd, err)
		}
	}
}
