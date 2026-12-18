// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package objectstore

var (
	// NewHTTPClient exports newHTTPClient for testing.
	NewHTTPClient = newHTTPClient
	// NewWithHTTPClient exports newClient for testing.
	NewWithHTTPClient = newClient
)

// ReloadCredentials exports reloadCredentials for testing.
func (c *Client) ReloadCredentials() {
	c.reloadCredentials()
}
