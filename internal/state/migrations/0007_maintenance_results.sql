ALTER TABLE operations ADD COLUMN maintenance_result TEXT
    CHECK (maintenance_result IS NULL OR json_valid(maintenance_result));
