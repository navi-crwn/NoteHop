package db

// LinkSSO turns a password account into a HOP ID account: it takes the account server's user id, e-mail and name,
// stops the password sign-in (an empty auth_hash never matches) and keeps the vault key, now opened with the vault
// phrase (vaultCheck, vaultWrap). Notes, links and recovery codes stay with the account. ErrTaken: that HOP ID
// already belongs to another account here. ErrConflict: the account is no longer a password account.
func (d *DB) LinkSSO(userID int64, ssoID, email, name, vaultCheck, vaultWrap string) error {
	res, err := d.Exec(`UPDATE users SET sso_id = ?, email = ?, display_name = ?, auth_hash = '', vault_check = ?, vault_wrap = ?
		WHERE id = ? AND (sso_id IS NULL OR sso_id = '')`, ssoID, email, name, vaultCheck, vaultWrap, userID)
	if isUnique(err) {
		return ErrTaken
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	return nil
}
