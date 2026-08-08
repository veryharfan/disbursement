INSERT INTO users (username, password_hash, role) VALUES
    ('superadmin', '$2a$10$4zCP1/.49YpaZFmy2ScUIuMeIEXUm/TvjRshMdcN0hQzVfNR1PXTW', 'superadmin'),
    ('admin',      '$2a$10$5nnd0TJtSdRMlfgFFXLLYOF.s9eNnLfbHa8zeyHJy4R3WmmHJqzOq', 'admin'),
    ('operator',   '$2a$10$X5e835kWTum6Uav2rvxmQ.mV58yDR9fTJcFLjjdjeIDZBA31QrZs.', 'operator')
ON CONFLICT (username) DO NOTHING;
