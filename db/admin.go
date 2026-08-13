package db

func createAdministrationTable() error {
    var schema = `
    CREATE TABLE IF NOT EXISTS administration (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        private_key_path TEXT NOT NULL,
        hashed_password TEXT NOT NULL,
        email TEXT NOT NULL UNIQUE,
        server_email TEXT NOT NULL,
        created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
    );
    `

    var _, err = DB.Exec(schema)
    return err
}

