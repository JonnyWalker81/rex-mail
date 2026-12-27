package main

import (
	"fmt"
	"strings"

	"rex-mail/internal/mail"
	"rex-mail/internal/ui"
)

// epoch counts the accounts that a block has been set to. The IDs that the UI
// holds carry the epoch that issued them, so that a command asked for before
// the config file changed cannot act on what has the same name or number in
// another account. They are made and read only here.
type epoch int

var errOtherAccount = fmt.Errorf("%w: it is of another account", mail.ErrStale)

func (e epoch) folderID(name string) ui.FolderID {
	return ui.FolderID(fmt.Sprintf("%d/%s", e, name))
}

// folder is the server's name of the folder that id stands for.
func (e epoch) folder(id ui.FolderID) (string, error) {
	name, ok := strings.CutPrefix(string(id), fmt.Sprintf("%d/", e))
	if !ok {
		return "", errOtherAccount
	}
	return name, nil
}

// A ui.MessageID is the epoch, the UIDVALIDITY and the UID that holds under it.
const messageIDFormat = "%d:%d:%d"

func (e epoch) messageID(id mail.MessageID) ui.MessageID {
	return ui.MessageID(fmt.Sprintf(messageIDFormat, e, id.UIDValidity, id.UID))
}

// message is the message that id stands for in folder.
func (e epoch) message(folder ui.FolderID, id ui.MessageID) (mail.MessageID, error) {
	name, err := e.folder(folder)
	if err != nil {
		return mail.MessageID{}, err
	}
	m := mail.MessageID{Folder: name}
	var issued epoch
	if _, err := fmt.Sscanf(string(id), messageIDFormat, &issued, &m.UIDValidity, &m.UID); err != nil {
		return mail.MessageID{}, fmt.Errorf("message ID %q: %w", id, err)
	}
	if issued != e {
		return mail.MessageID{}, errOtherAccount
	}
	return m, nil
}
