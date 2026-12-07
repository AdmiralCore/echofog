package v2api

import (
	"strings"
	"testing"
)

// A folder may carry the name of a person, spaces included: no part of a path stays.
func TestAPublicReportKeepsNoPartOfAPath(t *testing.T) {
	for _, p := range []string{
		`C:\Users\Ivan Petrov\AppData\Roaming\EchoFog\db`,
		`C:\Users\Иван Петров\Desktop\Петров.txt`,
		`C:\Users\Ivan Petrov\AppData\db`,
		`D:\Ivan\echofog\store\000001.vlog`,
		`D:\Работа\Петров\store`,
		`d:/Ivan Petrov/store`,
		`\NAS-IVAN\share\x`,
		`\host-ivan\Petrov share\x`,
		`%USERPROFILE%\Петров\db`,
		`~/Petrov Ivan/db`,
		`$HOME/petrov/db`,
		`/home/ivan/.echofog/db`,
		`/Users/Ivan Petrov/Library/db`,
		`/Volumes/Ivan Disk/db`,
		`/data/user/0/org.petrov.app/files`,
		`/srv/petrov`,
		`\Users\Petrov\db`,
		`.echofog\profiles\petrov\db`,
		`file:///C:/Users/Ivan Petrov/db`,
	} {
		for _, line := range []string{"10:15:10 ERROR open " + p + ": access denied code=io", "ERROR open path=\"" + p + "\" err=denied"} {
			got := PublicReport(line, nil)
			low := strings.ToLower(got)
			for _, s := range []string{"ivan", "petrov", "иван", "петров", "работа"} {
				if strings.Contains(low, s) {
					t.Errorf("%s: %q left %q", p, s, got)
				}
			}
			if !strings.Contains(got, "denied") || !strings.Contains(got, "10:15:10") && strings.HasPrefix(line, "10") {
				t.Errorf("%s: the rest was lost: %q", p, got)
			}
		}
	}
}

// The name of a file of the app says what broke and names nobody.
func TestAPublicReportKeepsTheNameOfAFileOfTheApp(t *testing.T) {
	got := PublicReport(`open C:\Users\Ivan Petrov\x\node.log: denied
read D:\Ivan\db\000001.vlog: bad
panic /home/ivan/src/echofog/internal/v2/app/chat.go:42
sizes 1/2 dir=out/in 5 KB/s`, nil)
	want := `open [path]/node.log: denied
read [path]/000001.vlog: bad
panic [path]/chat.go:42
sizes 1/2 dir=out/in 5 KB/s`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestAPublicReportKeepsNoNameOfTheMachineOrItsNetwork(t *testing.T) {
	got := PublicReport(`WARN x user=petrov username="Ivan Petrov" hostname=DESKTOP-PETROV7 ssid="Petrov home" bssid=petrov code=io`, nil)
	if strings.Contains(strings.ToLower(got), "petrov") || !strings.Contains(got, "code=io") {
		t.Errorf("got %q", got)
	}
}
