package auth

// SetAccountsForTest 直接替换内存账号列表，仅供其它包的测试使用。
func (s *Store) SetAccountsForTest(accounts []*Account) {
	s.mu.Lock()
	for _, account := range accounts {
		if account != nil {
			account.mu.Lock()
			account.codexPlanModels = &s.codexPlanModels
			account.mu.Unlock()
		}
	}
	s.accounts = append([]*Account(nil), accounts...)
	s.mu.Unlock()
}
