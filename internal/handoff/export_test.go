package handoff

// HearOnly has l hear only peers that run as uid, as though its process
// ran as uid: a peer of the test's own user is then one of another.
func (l *Listener) HearOnly(uid int) { l.uid = uid }

// SocketName is the socket's name in its folder.
const SocketName = socketName
