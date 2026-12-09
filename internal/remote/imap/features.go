package imap

import (
	goimap "github.com/emersion/go-imap/v2"
)

// Features are the IMAP extensions the server announced after signing
// in that OwnBridge can make use of. IMAP4rev2 implies NAMESPACE, MOVE
// and UIDPLUS; QRESYNC implies CONDSTORE.
type Features struct {
	ACL              bool // RFC 4314: rights per folder (MYRIGHTS)
	Namespace        bool // RFC 2342: personal, other users' and shared folders
	Quota            bool // RFC 9208 / 2087: storage and message limits
	Move             bool // RFC 6851
	UIDPlus          bool // RFC 4315
	SpecialUse       bool // RFC 6154
	ThreadReferences bool // RFC 5256 THREAD=REFERENCES
	CondStore        bool // RFC 7162
}

// Caps tells which extensions the connection's server offers.
func Caps(conn *Conn) Features { return FeaturesOf(conn.Caps()) }

// FeaturesOf reads Features from a capability set.
func FeaturesOf(caps goimap.CapSet) Features {
	f := Features{
		ACL:        caps.Has(goimap.CapACL),
		Namespace:  caps.Has(goimap.CapNamespace),
		Quota:      caps.Has(goimap.CapQuota),
		Move:       caps.Has(goimap.CapMove),
		UIDPlus:    caps.Has(goimap.CapUIDPlus),
		SpecialUse: caps.Has(goimap.CapSpecialUse),
		CondStore:  caps.Has(goimap.CapCondStore),
	}
	for _, alg := range caps.ThreadAlgorithms() {
		if alg == goimap.ThreadReferences {
			f.ThreadReferences = true
		}
	}
	return f
}
