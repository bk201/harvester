package console

import (
	"fmt"

	"github.com/jroimartin/gocui"
	"github.com/sirupsen/logrus"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/util"
	"github.com/harvester/harvester/pkg/installer/widgets"
)

const loginUser = "rancher"

type passwordWrapper struct {
	c                *Console
	passwordV        *widgets.Input
	passwordConfirmV *widgets.Input
}

func (p *passwordWrapper) passwordVConfirmKeyBinding(_ *gocui.Gui, _ *gocui.View) error {
	password1V, err := p.c.GetElement(passwordPanel)
	if err != nil {
		return err
	}
	userInputData.Password, err = password1V.GetData()
	if err != nil {
		return err
	}
	if userInputData.Password == "" {
		return p.c.setContentByName(validatorPanel, "Password is required")
	}
	return showNext(p.c, passwordConfirmPanel)
}

func (p *passwordWrapper) passwordVEscapeKeyBinding(_ *gocui.Gui, _ *gocui.View) error {
	var err error
	if err = p.passwordV.Close(); err != nil {
		return err
	}
	if err = p.passwordConfirmV.Close(); err != nil {
		return err
	}
	if err := p.c.setContentByName(notePanel, ""); err != nil {
		return err
	}
	if p.c.config.Install.Mode == config.ModeJoin {
		return showNext(p.c, askRolePanel)
	}
	return showNext(p.c, askCreatePanel)
}

func (p *passwordWrapper) passwordConfirmVArrowUpKeyBinding(_ *gocui.Gui, _ *gocui.View) error {
	var err error
	userInputData.PasswordConfirm, err = p.passwordConfirmV.GetData()
	if err != nil {
		return err
	}
	return showNext(p.c, passwordPanel)
}

func (p *passwordWrapper) passwordConfirmVKeyEnter(_ *gocui.Gui, _ *gocui.View) error {
	var err error
	userInputData.PasswordConfirm, err = p.passwordConfirmV.GetData()
	if err != nil {
		return err
	}
	if userInputData.Password != userInputData.PasswordConfirm {
		return p.c.setContentByName(validatorPanel, "Password mismatching")
	}
	if err = p.passwordV.Close(); err != nil {
		return err
	}
	if err = p.passwordConfirmV.Close(); err != nil {
		return err
	}
	encrypted, err := util.GetEncryptedPasswd(userInputData.Password)
	if err != nil {
		return err
	}
	p.c.config.Password = encrypted
	out, err := host.ApplyPassword(loginUser, encrypted)
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	logrus.Infof("Default user password updated: %s", out)
	return showDiskPage(p.c)
}

func (p *passwordWrapper) passwordConfirmVKeyEscape(_ *gocui.Gui, _ *gocui.View) error {
	var err error
	if err = p.passwordV.Close(); err != nil {
		return err
	}
	if err = p.passwordConfirmV.Close(); err != nil {
		return err
	}
	if err := p.c.setContentByName(notePanel, ""); err != nil {
		return err
	}
	if p.c.config.Install.Mode == config.ModeJoin {
		return showNext(p.c, askRolePanel)
	}
	return showNext(p.c, askCreatePanel)
}
