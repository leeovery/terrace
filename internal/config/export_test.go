package config

// Levels are the levels, least strict first.
func Levels() []Level { return []Level{LevelAllow, LevelHuman, LevelNever} }
