package channel

// SessionRouter maps (channelID, sessionID) pairs to compound session keys,
// preventing cross-channel session collisions in a shared SessionStore.
type SessionRouter struct{}

// Key returns channelID + ":" + sessionID.
func (r *SessionRouter) Key(channelID, sessionID string) string {
	return channelID + ":" + sessionID
}
