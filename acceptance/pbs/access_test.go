//go:build acceptance

package pbs_test

// Who may sign in and what they may do: a user made with a password and a token, given a role and losing it, signing in, and removed. A second
// factor and a password are the user's own to change, so a token is refused them.

import (
	"context"
	"slices"
	"testing"

	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

//nolint:paralleltest // the sweep lists users and grants
func TestAUserIsMadeSignsInAndIsRemoved(t *testing.T) {
	c := admin(t)
	ctx := t.Context()

	const user, password = "sdk-user@pbs", "made-up-user-password-1" //nolint:gosec // G101: a made-up password for the test server
	if _, err := c.PostAccessUsers(ctx, pbs.PostAccessUsersRequest{Userid: user, Password: password, Comment: madeBy}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := c.DeleteAccessUsersByUserid(context.WithoutCancel(ctx), user); err != nil {
			t.Errorf("removing the user: %v", err)
		}
	})
	if _, err := c.PutAccessUsersByUserid(ctx, user, pbs.PutAccessUsersByUseridRequest{Comment: changedBy}); err != nil {
		t.Error(err)
	} else if got, err := c.GetAccessUsersByUserid(ctx, user); err != nil || got.Answer.Comment != changedBy {
		t.Errorf("the user changed = %+v, %v", got.Answer, err)
	}

	// a token of its own, changed and removed; its secret is never shown
	made, err := c.PostAccessUsersByUseridTokenByTokenName(ctx, user, "sdk", pbs.PostAccessUsersByUseridTokenByTokenNameRequest{Comment: madeBy})
	if err != nil {
		t.Fatal(err)
	}
	if made.Answer == nil || made.Answer.Tokenid != user+"!sdk" || made.Answer.Value == "" {
		t.Errorf("the token made is %v, with a secret: %t", made.Answer != nil && made.Answer.Tokenid != "", made.Answer != nil && made.Answer.Value != "")
	}
	if _, err := c.PutAccessUsersByUseridTokenByTokenName(ctx, user, "sdk", pbs.PutAccessUsersByUseridTokenByTokenNameRequest{Comment: changedBy}); err != nil {
		t.Error(err)
	}
	if _, err := c.DeleteAccessUsersByUseridTokenByTokenName(ctx, user, "sdk"); err != nil {
		t.Error(err)
	}

	// a role on a datastore, then taken back
	const path, role = "/datastore/archive", "DatastoreReader"
	if _, err := c.PutAccessAcl(ctx, pbs.PutAccessAclRequest{Path: path, Role: role, AuthId: user}); err != nil || !granted(t, c, path, role, user) {
		t.Errorf("granting the user a role: %v", err)
	}
	if _, err := c.PutAccessAcl(ctx, pbs.PutAccessAclRequest{Path: path, Role: role, AuthId: user, Delete: new(true)}); err != nil || granted(t, c, path, role, user) {
		t.Errorf("taking the role back: %v", err)
	}

	// signing in with its password gives a ticket; a wrong one, none
	ticket, err := c.PostAccessTicket(ctx, pbs.PostAccessTicketRequest{Username: user, Password: password})
	if err != nil || ticket.Answer == nil || ticket.Answer.Ticket == "" || ticket.Answer.CSRFPreventionToken == "" || ticket.Answer.Username != user {
		t.Errorf("signing in: %v", err)
	}
	refused(t, "signing in with a wrong password", errOf(c.PostAccessTicket(ctx, pbs.PostAccessTicketRequest{Username: user, Password: "made-up-wrong-password"})), "the sign-in was refused")
	// a token has no ticket to sign out of, which answers OK all the same, and a console ticket never given is not taken
	if _, err := c.DeleteAccessTicket(ctx); err != nil {
		t.Errorf("signing out: %v", err)
	}
	refused(t, "a console ticket that was never given", errOf(c.PostAccessVncticket(ctx, pbs.PostAccessVncticketRequest{Authid: user, Path: "/system", Privs: "Sys.Console", Vncticket: "made-up-ticket"})), "Checking VNC ticket failed")

	// a second factor and a password are the user's own; unlocking one is not
	refused(t, "adding a second factor as a token", errOf(c.PostAccessTfaByUserid(ctx, user, pbs.PostAccessTfaByUseridRequest{Type: "recovery"})), "API tokens cannot access this API endpoint")
	refused(t, "changing a second factor as a token", errOf(c.PutAccessTfaByUseridById(ctx, "audit@pbs", "recovery", pbs.PutAccessTfaByUseridByIdRequest{Description: changedBy})), "API tokens cannot access this API endpoint")
	refused(t, "removing a second factor as a token", errOf(c.DeleteAccessTfaByUseridById(ctx, "audit@pbs", "recovery")), "API tokens cannot access this API endpoint")
	refused(t, "setting a password as a token", errOf(c.PutAccessPassword(ctx, pbs.PutAccessPasswordRequest{Userid: user, Password: "made-up-user-password-2"})), "API tokens cannot access this API endpoint") //nolint:gosec // G101: a made-up password for the test server
	if _, err := c.PutAccessUsersByUseridUnlockTfa(ctx, "audit@pbs"); err != nil {
		t.Errorf("letting a user with a second factor back in: %v", err)
	}
}

// granted says whether a user holds a role on a path itself.
func granted(t *testing.T, c *pbs.Client, path, role, user string) bool {
	t.Helper()

	acl, err := c.GetAccessAcl(t.Context(), pbs.GetAccessAclOptions{Path: path, Exact: new(true)})
	if err != nil {
		t.Fatal(err)
	}

	return slices.ContainsFunc(acl.Answer, func(a pbs.GetAccessAclAnswer) bool { return a.Ugid == user && a.Roleid == role })
}
