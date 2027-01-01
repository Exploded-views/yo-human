package bus

import "context"

// Threads reads the root named by id, or the roots with a scope (newest first, at most
// MaxThreads), each with the messages naming it in re (at most MaxReplies, oldest first) and its
// derived state. Exactly one of id and scope is given. It reads the node's crew only: another
// crew's id is not_found, the same as one that does not exist, and another crew's scope has no
// threads.
func (b *Bus) Threads(ctx context.Context, p Principal, id, scope string) ([]CrewThread, error) {
	if e := b.crewNode(p, "read your crew's threads"); e != nil {
		return nil, e
	}
	if e := checkThreadArgs(id, scope); e != nil {
		return nil, e
	}
	var out []CrewThread
	err := b.s.Read(ctx, func(x Reader) (err error) {
		out, err = threads(x, p.Swarm, id, scope)
		return err
	})
	if err != nil {
		return nil, mapStoreErr(err)
	}
	return out, nil
}

func checkThreadArgs(id, scope string) *Error {
	switch {
	case (id == "") == (scope == ""):
		return invalid("id", "exactly one of id and scope")
	case id != "" && !crewIDRE.MatchString(id):
		return invalid("id", "a message id such as aa-31")
	case scope != "" && !crewScopeRE.MatchString(scope):
		return invalid("scope", "a node, or repo#N or repo@sha, at most 128 characters")
	}
	return nil
}

func threads(x Reader, crew, id, scope string) ([]CrewThread, error) {
	roots, err := threadRoots(x, crew, id, scope)
	if err != nil {
		return nil, err
	}
	out := make([]CrewThread, 0, len(roots))
	for _, root := range roots {
		t := CrewThread{Root: root, State: root.State}
		t.ReplyCount, err = x.CrewReplyCount(crew, root.ID) // the true count, whatever the page holds
		if err == nil && id != "" {                         // by scope the count only, so one call stays small
			t.Replies, err = x.CrewReplies(crew, root.ID, MaxReplies)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func threadRoots(x Reader, crew, id, scope string) ([]CrewMessage, error) {
	if id == "" {
		return x.CrewByScope(crew, scope, MaxThreads)
	}
	root, found, err := x.CrewLatest(crew, id)
	if err == nil && !found {
		err = &Error{Code: CodeNotFound, What: "message", Valid: "the id of a message in your crew",
			Fix: "check the id, and read your crew's messages again"}
	}
	return []CrewMessage{root}, err
}
