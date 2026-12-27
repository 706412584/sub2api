-- Migration: Add check-in reward mode settings (fixed / random / increment).

INSERT INTO settings (key, value)
VALUES
	('checkin_reward_mode', 'fixed'),
	('checkin_reward_min_amount', '0.10000000'),
	('checkin_reward_max_amount', '0.50000000'),
	('checkin_reward_increment_amount', '0.10000000'),
	('checkin_reward_increment_max_amount', '5.00000000')
ON CONFLICT (key) DO NOTHING;
