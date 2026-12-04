CREATE TRIGGER IF NOT EXISTS trg_principals_seed_lock_slots
AFTER INSERT ON principals FOR EACH ROW
INSERT INTO iam_principal_lock_slots (principal_id, slot)
SELECT NEW.id, slots.slot FROM JSON_TABLE(
    '[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32]',
    '$[*]' COLUMNS (slot INT PATH '$')
) AS slots
