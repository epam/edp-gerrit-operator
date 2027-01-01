package gerrit

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/errors"
	"gopkg.in/resty.v1"
)

const (
	contentType = "Content-Type"
)

type AlreadyExistsError string

func (e AlreadyExistsError) Error() string {
	return string(e)
}

func IsErrAlreadyExists(err error) bool {
	var existsError AlreadyExistsError
	return errors.As(err, &existsError)
}

type DoesNotExistError string

func (e DoesNotExistError) Error() string {
	return string(e)
}

func IsErrDoesNotExist(err error) bool {
	var notExistsError DoesNotExistError
	return errors.As(err, &notExistsError)
}

type Group struct {
	ID      string        `json:"id"`
	GroupID int           `json:"group_id"`
	Members []GroupMember `json:"members"`
}

type GroupMember struct {
	AccountID int    `json:"_account_id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Username  string `json:"username"`
}

// matches compares the member with an account identifier in each form that Gerrit accepts, other than "self" and "me".
func (m *GroupMember) matches(accountID string) bool {
	return slices.ContainsFunc([]string{
		strconv.Itoa(m.AccountID),
		m.Username,
		m.Email,
		m.Name,
		fmt.Sprintf("%s <%s>", m.Name, m.Email),
		fmt.Sprintf("%s (%d)", m.Name, m.AccountID),
	}, func(id string) bool {
		return strings.EqualFold(id, accountID)
	})
}

// DeleteUserFromGroup returns DoesNotExistError only when the group does not exist or is not internal,
// or when the account is not its member.
func (gc *Client) DeleteUserFromGroup(groupName, username string) error {
	resp, err := gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		Delete(fmt.Sprintf("groups/%s/members/%s", escapeName(groupName), escapeName(username)))
	if err != nil {
		return errors.Wrapf(err, "Unable to get Gerrit groups")
	}

	if resp.StatusCode() == http.StatusNotFound {
		return gc.checkMemberIsGone(groupName, username)
	}

	if resp.StatusCode() == http.StatusMethodNotAllowed && gc.isExternalGroup(groupName) {
		return DoesNotExistError(fmt.Sprintf("group %s is not an internal group of Gerrit", groupName))
	}

	if resp.StatusCode() != http.StatusNoContent {
		return errors.Errorf("wrong response code: %d, body: %s", resp.StatusCode(), resp.String())
	}

	return nil
}

// Gerrit answers 405 to each member call for a group that is not internal. A proxy can refuse only the delete.
func (gc *Client) isExternalGroup(groupName string) bool {
	resp, err := gc.listMembers(groupName)

	return err == nil && resp.StatusCode() == http.StatusMethodNotAllowed
}

func (gc *Client) listMembers(groupName string) (*resty.Response, error) {
	return gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		Get(fmt.Sprintf("groups/%s/members/", escapeName(groupName)))
}

// checkMemberIsGone is for a 404 to the delete of a member. Gerrit gives this answer also when it does not resolve
// the account: it finds an inactive account only by its number, and no account by an ambiguous name.
func (gc *Client) checkMemberIsGone(groupName, accountID string) error {
	resp, err := gc.listMembers(groupName)
	if err := parseRestyResponse(resp, err); err != nil {
		return errors.Wrapf(err, "unable to get members of group %s", groupName)
	}

	var members []GroupMember
	if err := decodeGerritResponse(resp.String(), &members); err != nil {
		return errors.Wrapf(err, "unable to unmarshal members of group %s", groupName)
	}

	for i := range members {
		if members[i].matches(accountID) {
			return errors.Errorf("account %s is a member of group %s, but Gerrit does not find it: use the account number %d",
				accountID, groupName, members[i].AccountID)
		}
	}

	return DoesNotExistError(fmt.Sprintf("account %s is not a member of group %s", accountID, groupName))
}

func (gc *Client) AddUserToGroup(groupName, username string) (int, error) {
	resp, err := gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		Put(fmt.Sprintf("groups/%s/members/%s", escapeName(groupName), escapeName(username)))
	if err := parseRestyResponse(resp, err); err != nil {
		return 0, err
	}

	var member GroupMember
	if err := decodeGerritResponse(resp.String(), &member); err != nil {
		return 0, errors.Wrapf(err, "unable to read the member %s of group %s", username, groupName)
	}

	if member.AccountID == 0 {
		return 0, errors.Errorf("Gerrit gave no account number for the member %s of group %s", username, groupName)
	}

	return member.AccountID, nil
}

func (gc *Client) UpdateGroup(groupID, description string, visibleToAll bool) error {
	resp, err := gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		SetHeader(contentType, applicationJson).
		SetBody(map[string]interface{}{
			"description": description,
		}).
		Put(fmt.Sprintf("groups/%s/description", escapeName(groupID)))
	if err != nil {
		return errors.Wrap(err, "unable to update group")
	}

	if resp.IsError() {
		return errors.Errorf("status: %s, body: %s", resp.Status(), resp.String())
	}

	resp, err = gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		SetHeader(contentType, applicationJson).
		SetBody(map[string]interface{}{
			"visible_to_all": visibleToAll,
		}).
		Put(fmt.Sprintf("groups/%s/options", escapeName(groupID)))

	if err != nil {
		return errors.Wrap(err, "unable to update group")
	}

	if resp.IsError() {
		return errors.Errorf("status: %s, body: %s", resp.Status(), resp.String())
	}

	return nil
}

func (gc *Client) CreateGroup(name, description string, visibleToAll bool) (*Group, error) {
	resp, err := gc.resty.R().
		SetHeader(acceptHeader, applicationJson).
		SetHeader(contentType, applicationJson).
		SetBody(map[string]interface{}{
			"description":    description,
			"name":           name,
			"visible_to_all": visibleToAll,
		}).
		Put(fmt.Sprintf("groups/%s", escapeName(name)))
	if err != nil {
		return nil, errors.Wrap(err, "unable to create group")
	}

	if resp.IsError() {
		if resp.StatusCode() == http.StatusConflict {
			return nil, AlreadyExistsError("already exists")
		}

		return nil, errors.Errorf("status: %s, body: %s", resp.Status(), resp.String())
	}

	var gr Group
	if err := decodeGerritResponse(resp.String(), &gr); err != nil {
		return nil, errors.Wrap(err, "unable to unmarshal group response")
	}

	return &gr, nil
}
