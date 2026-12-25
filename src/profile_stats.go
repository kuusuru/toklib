package main

// ProfileEpisodesWatchedCount returns the number of distinct episodes with
// watch history recorded for profileID.
func (s *Store) ProfileEpisodesWatchedCount(profileID int64) (int, error) {
	if profileID <= 0 {
		return 0, nil
	}
	var count int
	err := s.reader().QueryRow(`SELECT COUNT(DISTINCT video_id) FROM progress WHERE profile_id=? AND video_id <> ''`, profileID).Scan(&count)
	return count, err
}
