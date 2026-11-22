package handoff

import "time"

// HearOnly has l hear only peers that run as uid, as though its process
// ran as uid: a peer of the test's own user is then one of another.
func (l *Listener) HearOnly(uid int) { l.uid = uid }

// Within has l give a peer read to send its keys, and take to take them.
func (l *Listener) Within(read, take time.Duration) { l.readWithin, l.takeWithin = read, take }

// SocketName is the socket's name in its folder.
const SocketName = socketName
