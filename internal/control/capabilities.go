package control

// Capabilities are the optional parts of an account's mail servers that
// OwnBridge can use: found by the connection test (TestReport), stored
// with the account, shown in the web interface and used to offer tools
// (AccountGrant). They say what the servers offered at the last test; the
// mail driver decides at each call what it can do now.
type Capabilities struct {
	// OutOfOffice: the out-of-office reply can be read and set
	// (ManageSieve with vacation, or JMAP).
	OutOfOffice bool `json:"out_of_office"`
	// Quota: the storage used and allowed can be read.
	Quota bool `json:"quota"`
	// Shared: shared and other people's mailboxes can be listed.
	Shared bool `json:"shared"`
	// SenderIdentities: the server says which sender addresses it allows
	// (JMAP).
	SenderIdentities bool `json:"sender_identities"`
	// CrossFolderSort: one search sorts across all folders (JMAP).
	CrossFolderSort bool `json:"cross_folder_sort"`
}

// The stored names of the capabilities (accountRow.Capabilities). Never
// rename one.
const (
	capOutOfOffice      = "out_of_office"
	capQuota            = "quota"
	capShared           = "shared"
	capSenderIdentities = "sender_identities"
	capCrossFolderSort  = "cross_folder_sort"
)

// names are the stored names of c.
func (c Capabilities) names() []string {
	out := []string{}
	for _, x := range []struct {
		on   bool
		name string
	}{{c.OutOfOffice, capOutOfOffice}, {c.Quota, capQuota}, {c.Shared, capShared},
		{c.SenderIdentities, capSenderIdentities}, {c.CrossFolderSort, capCrossFolderSort}} {
		if x.on {
			out = append(out, x.name)
		}
	}
	return out
}

// capabilitiesOf reads stored names; unknown ones are ignored.
func capabilitiesOf(names []string) Capabilities {
	var c Capabilities
	for _, n := range names {
		switch n {
		case capOutOfOffice:
			c.OutOfOffice = true
		case capQuota:
			c.Quota = true
		case capShared:
			c.Shared = true
		case capSenderIdentities:
			c.SenderIdentities = true
		case capCrossFolderSort:
			c.CrossFolderSort = true
		}
	}
	return c
}

// errOutOfOfficeNeedsAnyone: an out-of-office reply answers every sender,
// so turning it on is sending to anyone (OwnMail's rule and words).
var errOutOfOfficeNeedsAnyone = coded(Forbidden, "out_of_office_needs_anyone",
	"Turning the out-of-office reply on needs the right to send mail to anyone, because it answers every sender, "+
		"also outside the organisation. This program may only turn it off; the person can connect it again with more rights")

// MayOutOfOffice returns the account if the program may change its
// out-of-office reply: turning it off needs organising, turning it on
// (on true) also sending with the policy "anyone", since the reply
// answers every sender. Reading it needs only reading (Account).
func (a *Access) MayOutOfOffice(address string, on bool) (*AccountGrant, error) {
	g, err := a.may(address, "change the out-of-office reply", func(g *AccountGrant) bool { return g.Organise })
	if err != nil {
		return nil, err
	}
	if on && (!g.Send || g.SendPolicy != PolicyAnyone) {
		return nil, errOutOfOfficeNeedsAnyone
	}
	if on && g.Confirm {
		// The replies would go out without the person confirming them.
		return nil, errOutOfOfficeConfirm
	}
	return g, nil
}

var errOutOfOfficeConfirm = coded(Forbidden, "out_of_office_confirm",
	"Turning the out-of-office reply on would send replies the person does not confirm, and in this space they confirm every message. "+
		"This program may only turn it off; the person can turn it on in their mail program")
