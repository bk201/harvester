package host

import (
	"fmt"
	"os"
	"os/exec"

	yipSchema "github.com/rancher/yip/pkg/schema"
	"gopkg.in/yaml.v3"
)

// ApplyPassword sets the password hash of an existing user on the live
// system with yip.
func ApplyPassword(username, passwordHash string) ([]byte, error) {
	user := yipSchema.User{
		Name:         username,
		PasswordHash: passwordHash,
	}
	if !user.Exists() {
		return []byte(fmt.Sprintf("user %s doesn't exist.. skip password configuration", user.Name)), nil
	}

	conf := &yipSchema.YipConfig{
		Name: "User Password Configuration",
		Stages: map[string][]yipSchema.Stage{
			"live": {
				yipSchema.Stage{
					Users: map[string]yipSchema.User{
						username: user,
					},
				},
			},
		},
	}
	bytes, err := yaml.Marshal(conf)
	if err != nil {
		return nil, err
	}

	liveFile, err := os.CreateTemp("/tmp", "live.XXXXXXXX")
	if err != nil {
		return nil, err
	}
	defer os.Remove(liveFile.Name()) //nolint:errcheck
	if _, err := liveFile.Write(bytes); err != nil {
		return nil, err
	}

	// #nosec G204
	cmd := exec.Command("/usr/bin/yip", "-s", "live", liveFile.Name())
	cmd.Env = os.Environ()
	return cmd.CombinedOutput()
}
