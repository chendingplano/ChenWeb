package rootaccount

import "testing"

func TestLoadRootAccountConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    rootAccountConfig
		skipped bool // true when the password is missing
	}{
		{
			name: "defaults applied",
			env:  map[string]string{envRootPassword: "s3cret-pass"},
			want: rootAccountConfig{Username: "root", Email: "root@chenweb.local", Password: "s3cret-pass"},
		},
		{
			name: "overrides applied and trimmed",
			env: map[string]string{
				envRootUsername: "  superuser ",
				envRootEmail:    "\tops@example.com\n",
				envRootPassword: "  pw-with-space  ",
			},
			want: rootAccountConfig{Username: "superuser", Email: "ops@example.com", Password: "pw-with-space"},
		},
		{
			name: "blank overrides fall back to defaults",
			env:  map[string]string{envRootUsername: "   ", envRootEmail: "", envRootPassword: "x"},
			want: rootAccountConfig{Username: "root", Email: "root@chenweb.local", Password: "x"},
		},
		{
			name:    "password unset",
			env:     map[string]string{},
			want:    rootAccountConfig{Username: "root", Email: "root@chenweb.local"},
			skipped: true,
		},
		{
			name:    "password whitespace only",
			env:     map[string]string{envRootPassword: "   "},
			want:    rootAccountConfig{Username: "root", Email: "root@chenweb.local"},
			skipped: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{envRootUsername, envRootEmail, envRootPassword} {
				t.Setenv(k, tc.env[k])
			}
			got := loadRootAccountConfig()
			if got != tc.want {
				t.Fatalf("loadRootAccountConfig() = %+v, want %+v", got, tc.want)
			}
			if (got.Password == "") != tc.skipped {
				t.Fatalf("password empty = %v, want %v", got.Password == "", tc.skipped)
			}
		})
	}
}
