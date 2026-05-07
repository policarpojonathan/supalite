<script>
  const menu = [
    { id: "overview", label: "Overview", icon: "" },
    { id: "table", label: "Table Editor", icon: "" },
    { id: "sql", label: "SQL Editor", icon: "" },
    { id: "database", label: "Schema", icon: "" },
    { id: "api", label: "API", icon: "" },
    { id: "realtime", label: "Realtime", icon: "" },
    { id: "settings", label: "Settings", icon: "" },
  ];

  let activeView = "overview";
  let projects = [];
  let activeProject = null;
  let newProjectName = "";
  let schema = { tables: [] };
  let table = "";
  let rows = [];
  let recordDraft = {};
  let rowDraft = "{}";
  let patchDraft = '{"set":{}}';
  let filter = "";
  let events = [];
  let realtimeStatus = "connecting";
  let sqlDraft = "select name, type from sqlite_master where type in ('table', 'view') order by name;";
  let sqlResult = null;
  let createTableName = "";
  let createTableColumns = [
    { name: "id", type: "integer", defaultValue: "", primary: true, notNull: false },
    { name: "created_at", type: "datetime", defaultValue: "CURRENT_TIMESTAMP", primary: false, notNull: true },
  ];
  let renameProjectName = "";
  let deleteConfirmName = "";
  let schemaEdit = {};
  let message = "";
  let loading = true;
  let apiBase = window.location.origin;
  let apiTable = "";
  let copiedAPI = "";
  let backupFile = null;

  $: activeProject = projects.find((p) => p.active) || projects[0] || null;
  $: if (activeProject && !renameProjectName) renameProjectName = activeProject.name;
  $: activeLabel = menu.find((item) => item.id === activeView)?.label || "Project";
  $: selectedTable = schema.tables.find((item) => item.name === table) || null;
  $: insertableColumns = selectedTable?.columns || [];
  $: apiTableName = apiTable || table || schema.tables[0]?.name || "";
  $: apiSelectedTable = schema.tables.find((item) => item.name === apiTableName) || null;
  $: tableCount = schema.tables.length;
  $: columnCount = schema.tables.reduce((sum, t) => sum + (t.columns?.length || 0), 0);

  function setView(view) {
    activeView = view;
    message = "";
  }

  async function api(path, options = {}) {
    const res = await fetch(path, options);
    const text = await res.text();
    const data = text ? JSON.parse(text) : null;
    if (!res.ok) throw new Error(data?.error || res.statusText);
    return data;
  }

  async function loadProjects() {
    projects = (await api("/api/projects")) || [];
  }

  async function createProject() {
    const name = newProjectName.trim();
    if (!name) return;
    try {
      await api("/api/projects", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
      });
      newProjectName = "";
      message = `Database ${name} created`;
      renameProjectName = name;
      await refreshAll();
    } catch (err) {
      message = err.message;
    }
  }

  async function switchProject(name) {
    try {
      await api("/api/projects/switch", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
      });
      table = "";
      rows = [];
      recordDraft = {};
      apiTable = "";
      renameProjectName = name;
      message = `Active database: ${name}`;
      await refreshAll();
    } catch (err) {
      message = err.message;
    }
  }

  async function refreshAll() {
    loading = true;
    try {
      await loadProjects();
      await loadSchema();
    } catch (err) {
      message = err.message;
    } finally {
      loading = false;
    }
  }

  async function loadSchema() {
    schema = (await api("/api/meta/schema")) || { tables: [] };
    schema.tables = schema.tables || [];
    if (!table && schema.tables.length > 0) {
      table = schema.tables[0].name;
      await loadRows();
    }
    hydrateSchemaEditors();
  }

  function hydrateSchemaEditors() {
    const next = {};
    for (const t of schema.tables) {
      next[t.name] = schemaEdit[t.name] || { rename: t.name, addColumnName: "", addColumnType: "text", showSettings: false };
    }
    schemaEdit = next;
  }

  async function refreshSchema() {
    schema = (await api("/api/meta/schema/refresh", { method: "POST" })) || { tables: [] };
    schema.tables = schema.tables || [];
    if (!table && schema.tables.length > 0) table = schema.tables[0].name;
    hydrateSchemaEditors();
    message = "Schema refreshed";
  }

  async function selectTable(name) {
    table = name;
    apiTable = name;
    recordDraft = {};
    activeView = "table";
    message = "";
    await loadRows();
  }

  async function loadRows() {
    if (!table) return;
    try {
      const query = filter ? `?${filter}` : "";
      rows = (await api(`/api/rest/v1/${table}${query}`)) || [];
    } catch (err) {
      message = err.message;
    }
  }

  function coerceValue(value, dataType = "") {
    const type = dataType.toLowerCase();
    if (value === "") return undefined;
    if (type.includes("int")) return Number.parseInt(value, 10);
    if (type.includes("real") || type.includes("numeric") || type.includes("double") || type.includes("float")) return Number.parseFloat(value);
    if (type.includes("bool")) return Boolean(value);
    return value;
  }

  function updateRecordDraft(column, value) {
    recordDraft = { ...recordDraft, [column]: value };
  }

  function buildRecordPayload() {
    const payload = {};
    for (const column of insertableColumns) {
      const raw = recordDraft[column.name] ?? "";
      const value = coerceValue(raw, column.dataType || column.type);
      if (value !== undefined && !Number.isNaN(value)) payload[column.name] = value;
    }
    return payload;
  }

  async function insertRecord() {
    if (!table) return;
    const body = buildRecordPayload();
    if (Object.keys(body).length === 0) {
      message = "Fill in at least one field";
      return;
    }
    try {
      const data = await api(`/api/rest/v1/${table}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      message = JSON.stringify(data);
      recordDraft = {};
      await loadRows();
    } catch (err) {
      message = err.message;
    }
  }

  async function insertRow() {
    try {
      const body = JSON.parse(rowDraft || "{}");
      const data = await api(`/api/rest/v1/${table}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      message = JSON.stringify(data);
      await loadRows();
    } catch (err) {
      message = err.message;
    }
  }

  async function patchRows() {
    try {
      const body = JSON.parse(patchDraft || "{}");
      const query = filter ? `?${filter}` : "";
      const data = await api(`/api/rest/v1/${table}${query}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      message = JSON.stringify(data);
      await loadRows();
    } catch (err) {
      message = err.message;
    }
  }

  async function deleteRows() {
    if (!filter) {
      message = "Set a filter before deleting";
      return;
    }
    if (!confirm("Are you sure you want to delete all rows matching this filter?")) return;
    try {
      const data = await api(`/api/rest/v1/${table}?${filter}`, { method: "DELETE" });
      message = JSON.stringify(data);
      await loadRows();
    } catch (err) {
      message = err.message;
    }
  }

  async function deleteRow(row) {
    const pkCols = (selectedTable?.columns || []).filter((c) => c.primaryKey);
    let rowFilter = "";
    if (pkCols.length === 0) {
      if (!confirm("No primary key found. Delete using all columns as filter?")) return;
      rowFilter = (selectedTable?.columns || []).map((c) => `${c.name}=eq.${row[c.name]}`).join("&");
    } else {
      rowFilter = pkCols.map((c) => `${c.name}=eq.${row[c.name]}`).join("&");
    }
    try {
      await api(`/api/rest/v1/${table}?${rowFilter}`, { method: "DELETE" });
      message = "Row deleted";
      await loadRows();
    } catch (err) {
      message = err.message;
    }
  }

  async function runSQLStatement(sql) {
    const result = await api("/api/sql", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ sql }),
    });
    await loadSchema();
    if (table) await loadRows();
    return result;
  }

  async function runSQL() {
    try {
      sqlResult = await runSQLStatement(sqlDraft);
      message = "SQL executed";
    } catch (err) {
      message = err.message;
    }
  }

  function quoteIdent(value) {
    return `"${String(value).replaceAll('"', '""')}"`;
  }

  function columnSQL(column) {
    const parts = [quoteIdent(column.name.trim()), column.type];
    if (column.primary) parts.push("primary key");
    if (column.notNull && !column.primary) parts.push("not null");
    if (column.defaultValue?.trim()) parts.push(`default ${column.defaultValue.trim()}`);
    if (column.fkTable && column.fkColumn) {
      parts.push(`references ${quoteIdent(column.fkTable)}(${quoteIdent(column.fkColumn)})`);
    }
    return parts.join(" ");
  }

  function addColumn() {
    createTableColumns = [...createTableColumns, { name: "", type: "text", defaultValue: "", primary: false, notNull: false, fkTable: "", fkColumn: "", showFK: false }];
  }

  function removeColumn(index) {
    if (createTableColumns.length <= 1) return;
    createTableColumns = createTableColumns.filter((_, i) => i !== index);
  }

  function updateColumn(index, field, value) {
    const newCols = [...createTableColumns];
    newCols[index][field] = value;
    
    // Auto-match type for Foreign Keys
    if (field === "fkColumn" && value && newCols[index].fkTable) {
      const refTable = schema.tables.find(t => t.name === newCols[index].fkTable);
      const refCol = refTable?.columns.find(c => c.name === value);
      if (refCol) {
        newCols[index].type = (refCol.dataType || refCol.type || "text").toLowerCase();
      }
    }
    
    createTableColumns = newCols;
  }

  async function createTable() {
    const name = createTableName.trim();
    const columns = createTableColumns.filter((column) => column.name.trim());
    if (!name || columns.length === 0) {
      message = "Provide a table name and at least one column";
      return;
    }
    try {
      sqlResult = await runSQLStatement(`create table if not exists ${quoteIdent(name)} (${columns.map(columnSQL).join(", ")})`);
      createTableName = "";
      createTableColumns = [
        { name: "id", type: "integer", defaultValue: "", primary: true, notNull: false },
        { name: "created_at", type: "datetime", defaultValue: "CURRENT_TIMESTAMP", primary: false, notNull: true },
      ];
      table = name;
      message = "Table created";
    } catch (err) {
      message = err.message;
    }
  }

  async function renameTable(tableName) {
    const nextName = (schemaEdit[tableName]?.rename || "").trim();
    if (!nextName || nextName === tableName) return;
    try {
      await runSQLStatement(`alter table ${quoteIdent(tableName)} rename to ${quoteIdent(nextName)}`);
      if (table === tableName) table = nextName;
      message = `Table renamed to ${nextName}`;
    } catch (err) {
      message = err.message;
    }
  }

  async function addTableColumn(tableName) {
    const draft = schemaEdit[tableName] || {};
    const colName = (draft.addColumnName || "").trim();
    const colType = (draft.addColumnType || "text").trim();
    if (!colName) {
      message = "Column name is required";
      return;
    }
    try {
      await runSQLStatement(`alter table ${quoteIdent(tableName)} add column ${quoteIdent(colName)} ${colType}`);
      schemaEdit = { ...schemaEdit, [tableName]: { ...draft, addColumnName: "" } };
      message = `Column ${colName} added to ${tableName}`;
    } catch (err) {
      message = err.message;
    }
  }

  async function renameProject() {
    const newName = renameProjectName.trim();
    if (!activeProject || !newName || newName === activeProject.name) return;
    try {
      await api("/api/projects/rename", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: activeProject.name, newName }),
      });
      message = "Database renamed";
      await refreshAll();
    } catch (err) {
      message = err.message;
    }
  }

  async function deleteProject() {
    if (!activeProject || deleteConfirmName !== activeProject.name) {
      message = "Type the database name to confirm deletion";
      return;
    }
    try {
      await api(`/api/projects/${encodeURIComponent(activeProject.name)}`, { method: "DELETE" });
      deleteConfirmName = "";
      table = "";
      rows = [];
      message = "Database deleted";
      await refreshAll();
    } catch (err) {
      message = err.message;
    }
  }

  function connectRealtime() {
    const wsProto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${wsProto}//${location.host}/api/ws`);
    ws.onopen = () => (realtimeStatus = "connected");
    ws.onclose = () => (realtimeStatus = "disconnected");
    ws.onerror = () => (realtimeStatus = "error");
    ws.onmessage = (evt) => {
      events = [JSON.parse(evt.data), ...events].slice(0, 12);
      loadRows();
    };
  }

  let apiSelectedTableName = "";
  $: apiSelectedTable = schema.tables.find(t => t.name === apiSelectedTableName) || schema.tables[0];
  $: if (!apiSelectedTableName && schema.tables.length > 0) apiSelectedTableName = schema.tables[0].name;

  function tableEndpoint() {
    if (!apiSelectedTable) return `${apiBase}/api/rest/v1/{table}`;
    return `${apiBase}/api/rest/v1/${encodeURIComponent(apiSelectedTable.name)}`;
  }

  function samplePayload(columns = apiSelectedTable?.columns || []) {
    const payload = {};
    for (const col of columns) {
      if (col.primaryKey) continue;
      const type = (col.dataType || col.type || "").toLowerCase();
      if (type.includes("int")) payload[col.name] = 123;
      else if (type.includes("real") || type.includes("numeric")) payload[col.name] = 12.5;
      else if (type.includes("bool")) payload[col.name] = true;
      else if (type.includes("date") || type.includes("time")) payload[col.name] = "2026-05-07T12:00:00Z";
      else payload[col.name] = `example_${col.name}`;
    }
    return payload;
  }

  $: apiRows = (() => {
    if (!apiSelectedTable) return [];
    const endpoint = tableEndpoint();
    const sample = samplePayload();
    return [
      {
        title: "Read all rows",
        method: "GET",
        cmd: `curl '${endpoint}'`,
      },
      {
        title: "Read with filters",
        method: "GET",
        cmd: `curl '${endpoint}?id=eq.1&limit=10'`,
      },
      {
        title: "Insert a row",
        method: "POST",
        cmd: `curl -X POST '${endpoint}' \\\n  -H "Content-Type: application/json" \\\n  -d '${JSON.stringify(sample)}'`,
      },
      {
        title: "Update rows",
        method: "PATCH",
        cmd: `curl -X PATCH '${endpoint}?id=eq.1' \\\n  -H "Content-Type: application/json" \\\n  -d '${JSON.stringify({ set: sample })}'`,
      },
      {
        title: "Delete rows",
        method: "DELETE",
        cmd: `curl -X DELETE '${endpoint}?id=eq.1'`,
      },
    ];
  })();

  async function copyText(label, value) {
    try {
      await navigator.clipboard.writeText(value);
      copiedAPI = label;
      setTimeout(() => {
        if (copiedAPI === label) copiedAPI = "";
      }, 1600);
    } catch {
      message = "Could not copy to clipboard";
    }
  }

  async function downloadBackup() {
    window.open("/api/backup/download", "_blank");
  }

  async function restoreBackup() {
    if (!backupFile) {
      message = "Select a backup file first";
      return;
    }
    const form = new FormData();
    form.append("file", backupFile);
    try {
      await api("/api/backup/restore", { method: "POST", body: form });
      message = "Backup restored";
      await refreshAll();
    } catch (err) {
      message = err.message;
    }
  }

  function formatCell(value) {
    if (value === null || value === undefined) return "NULL";
    if (typeof value === "object") return JSON.stringify(value);
    return String(value);
  }

  function columnType(col) {
    return col.dataType || col.type || "";
  }

  function formatSize(bytes = 0) {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
  }

  refreshAll().then(connectRealtime);
</script>

<main class="shell">
  <aside class="sidebar">
    <div class="brand"><div class="bolt">◆</div><strong>Supalite</strong></div>
    <div class="project-box">
      <label for="project-select">Database</label>
      <select id="project-select" value={activeProject?.name || ""} on:change={(e) => switchProject(e.currentTarget.value)}>
        {#each projects as project}<option value={project.name}>{project.name}</option>{/each}
      </select>
      <div class="create-row">
        <input bind:value={newProjectName} placeholder="new_database" />
        <button class="icon-button" on:click={createProject}>+</button>
      </div>
    </div>
    <nav>
      {#each menu as item}
        <button class:active={activeView === item.id} on:click={() => setView(item.id)}>
          <em>{item.label}</em>
        </button>
      {/each}
    </nav>
  </aside>

  <section class="workspace">
    <header class="topbar">
      <div><p>{activeProject?.path || "No database selected"}</p><h1>{activeLabel}</h1></div>
    </header>
    {#if message}<div class="notice">{message}</div>{/if}
    {#if loading}
      <div class="empty">Loading...</div>
    {:else if activeView === "overview"}
      <div class="metrics">
        <div><span>{tableCount}</span><p>Tables</p></div>
        <div><span>{columnCount}</span><p>Columns</p></div>
        <div><span>{projects.length}</span><p>Databases</p></div>
        <div><span>{formatSize(activeProject?.size)}</span><p>File size</p></div>
      </div>
      <div class="split">
        <section class="panel">
          <h2>Databases</h2>
          {#each projects as project}
            <button class="project-line" class:active={project.active} on:click={() => switchProject(project.name)}>
              <span>{project.name}</span>
              <small>{formatSize(project.size)}</small>
            </button>
          {/each}
        </section>
        <section class="panel">
          <h2>Tables</h2>
          {#if schema.tables.length === 0}
            <p class="muted">No user tables found in this SQLite file.</p>
          {/if}
          {#each schema.tables as t}
            <button class="project-line" on:click={() => selectTable(t.name)}>
              <span>{t.name}</span>
              <small>{t.columns?.length || 0} cols</small>
            </button>
          {/each}
        </section>
      </div>
    {:else if activeView === "table"}
      <div class="editor-layout">
        <aside class="table-list">
          <h2>Tables</h2>
          {#each schema.tables as t}<button class:active={table === t.name} on:click={() => selectTable(t.name)}>{t.name}</button>{/each}
        </aside>
        <section class="panel editor">
          <div class="table-toolbar">
            <div class="table-toolbar-main">
              <div class="toolbar-chip">{table || "No table selected"}</div>
              <input bind:value={filter} placeholder="id=eq.1&limit=20" />
            </div>
            <div class="table-toolbar-actions">
              <button on:click={loadRows}>Run query</button>
              <button on:click={() => (filter = "")}>Clear</button>
            </div>
          </div>
          <div class="data-grid-shell">
            <table class="data-grid">
              <thead>
                <tr>
                  {#each insertableColumns as col}
                    <th>
                      <div class="th-wrap">
                        <span>{col.name}</span>
                        <small>{columnType(col)}</small>
                      </div>
                    </th>
                  {/each}
                  <th style="width: 50px;"></th>
                </tr>
              </thead>
              <tbody>{#if rows.length === 0}<tr><td class="empty-row" colspan={insertableColumns.length + 1 || 1}>No rows found.</td></tr>{:else}{#each rows as row}<tr>{#each insertableColumns as col}<td title={formatCell(row[col.name])}>{formatCell(row[col.name])}</td>{/each}<td><button class="icon-button danger ghost" on:click={() => deleteRow(row)} title="Delete row">×</button></td></tr>{/each}{/if}</tbody>
            </table>
          </div>
          <div class="record-panel">
            <div class="record-head">
              <div>
                <h3>New record</h3>
                <p class="muted">Fill the fields below and insert one row.</p>
              </div>
              <button class="primary" disabled={!table} on:click={insertRecord}>Insert record</button>
            </div>
            <div class="record-grid">
              {#each insertableColumns as col}
                <label class="record-field">
                  <span class="record-label">{col.name}</span>
                  <small>{col.dataType || col.type}</small>
                  <input value={recordDraft[col.name] ?? ""} on:input={(e) => updateRecordDraft(col.name, e.currentTarget.value)} placeholder="Value" />
                </label>
              {/each}
            </div>
          </div>
          <div class="forms">
            <div class="form-card">
              <h3>Advanced insert JSON</h3>
              <textarea bind:value={rowDraft} rows="6"></textarea>
              <div class="inline-actions">
                <button disabled={!table} on:click={insertRow}>Insert JSON</button>
              </div>
            </div>
            <div class="form-card">
              <h3>Patch JSON</h3>
              <textarea bind:value={patchDraft} rows="6"></textarea>
              <div class="inline-actions">
                <button disabled={!table} on:click={patchRows}>Update rows</button>
                <button class="danger" disabled={!table} on:click={deleteRows}>Delete by filter</button>
              </div>
            </div>
          </div>
        </section>
      </div>
    {:else if activeView === "sql"}
      <section class="panel editor"><h2>SQLite SQL</h2><textarea class="sql-box" bind:value={sqlDraft} rows="9"></textarea><div class="actions compact-actions"><button class="primary" on:click={runSQL}>Run SQL</button></div><pre>{JSON.stringify(sqlResult, null, 2)}</pre></section>
    {:else if activeView === "database"}
      <div class="schema-layout">
        <section class="schema-main">
          <div class="section-header">
            <div>
              <h2>Schema Overview</h2>
              <p class="muted">{schema.tables.length} tables in this database</p>
            </div>
            <button class="primary" on:click={() => (activeView = "overview")}>Back to Dashboard</button>
          </div>

          <div class="schema-grid">
            <div class="table-blueprint create-card">
              <div class="blueprint-header">
                <div class="blueprint-title">
                  <span class="icon">+</span>
                  <strong>Create New Table</strong>
                </div>
              </div>
              <div class="blueprint-body create-form">
                <div class="field">
                  <input bind:value={createTableName} placeholder="Table name (e.g. users)" />
                </div>
                <div class="mini-columns">
                  {#each createTableColumns as column, index}
                    <div class="mini-col-row-wrapper">
                      <div class="mini-col-row">
                        <input value={column.name} on:input={(e) => updateColumn(index, "name", e.currentTarget.value)} placeholder="name" />
                        <select value={column.type} on:change={(e) => updateColumn(index, "type", e.currentTarget.value)}>
                          <option value="integer">int</option>
                          <option value="text">text</option>
                          <option value="real">real</option>
                          <option value="datetime">date</option>
                          <option value="boolean">bool</option>
                        </select>
                        <div class="col-actions">
                          <button class="icon-button ghost {column.showFK ? 'active' : ''}" on:click={() => updateColumn(index, "showFK", !column.showFK)} title="Foreign Key">🔗</button>
                          <button class="icon-button danger ghost" on:click={() => removeColumn(index)}>×</button>
                        </div>
                      </div>
                      {#if column.showFK}
                        <div class="fk-settings">
                          <select value={column.fkTable} on:change={(e) => updateColumn(index, "fkTable", e.currentTarget.value)}>
                            <option value="">Ref Table</option>
                            {#each schema.tables as t}<option value={t.name}>{t.name}</option>{/each}
                          </select>
                          <select value={column.fkColumn} on:change={(e) => updateColumn(index, "fkColumn", e.currentTarget.value)}>
                            <option value="">Ref Col</option>
                            {#if column.fkTable}
                              {#each schema.tables.find(t => t.name === column.fkTable)?.columns || [] as c}
                                <option value={c.name}>{c.name}</option>
                              {/each}
                            {/if}
                          </select>
                        </div>
                      {/if}
                    </div>
                  {/each}
                  <button class="link-btn" on:click={addColumn}>+ Add column</button>
                </div>
                <button class="primary full-width" on:click={createTable}>Create Table</button>
              </div>
            </div>

            {#each schema.tables as t}
              <div class="table-blueprint">
                <div class="blueprint-header">
                  <div class="blueprint-title">
                    <span class="icon">▤</span>
                    <strong>{t.name}</strong>
                  </div>
                  <div class="blueprint-actions">
                    <button class="icon-button ghost" on:click={() => (schemaEdit[t.name].showSettings = !schemaEdit[t.name].showSettings)}>⚙</button>
                  </div>
                </div>

                <div class="blueprint-body">
                  <div class="blueprint-cols">
                    {#each t.columns || [] as col}
                      <div class="col-item">
                        <div class="col-main">
                          <span class="col-name">{col.name}</span>
                          <span class="col-type">{col.dataType || col.type}</span>
                        </div>
                        <div class="col-badges">
                          {#if col.primaryKey}<span class="badge pk">PK</span>{/if}
                          {#if col.isForeignKey}<span class="badge fk">FK</span>{/if}
                          {#if col.notNull}<span class="badge nn">NN</span>{/if}
                        </div>
                      </div>
                    {/each}
                  </div>

                  {#if schemaEdit[t.name]?.showSettings}
                    <div class="blueprint-settings">
                      <div class="settings-group">
                        <label>Rename Table</label>
                        <div class="inline-form">
                          <input
                            value={schemaEdit[t.name]?.rename || t.name}
                            on:input={(e) => (schemaEdit = { ...schemaEdit, [t.name]: { ...schemaEdit[t.name], rename: e.currentTarget.value } })}
                          />
                          <button class="primary small" on:click={() => renameTable(t.name)}>Rename</button>
                        </div>
                      </div>
                      <div class="settings-group">
                        <label>Add Column</label>
                        <div class="inline-form">
                          <input
                            placeholder="column_name"
                            value={schemaEdit[t.name]?.addColumnName || ""}
                            on:input={(e) => (schemaEdit = { ...schemaEdit, [t.name]: { ...schemaEdit[t.name], addColumnName: e.currentTarget.value } })}
                          />
                          <select
                            value={schemaEdit[t.name]?.addColumnType || "text"}
                            on:change={(e) => (schemaEdit = { ...schemaEdit, [t.name]: { ...schemaEdit[t.name], addColumnType: e.currentTarget.value } })}
                          >
                            <option value="text">text</option>
                            <option value="integer">integer</option>
                            <option value="real">real</option>
                            <option value="datetime">datetime</option>
                            <option value="boolean">boolean</option>
                          </select>
                          <button class="primary small" on:click={() => addTableColumn(t.name)}>+</button>
                        </div>
                      </div>
                    </div>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        </section>
      </div>
    {:else if activeView === "api"}
      <section class="panel api-panel">
        <div class="section-head"><div><h2>Table API</h2><p class="muted">Auto-generated REST API for your active SQLite file.</p></div></div>
        <div class="api-controls">
          <label>Base URL<input bind:value={apiBase} /></label>
          <label>Table
            <select bind:value={apiSelectedTableName}>
              {#each schema.tables as t}
                <option value={t.name}>{t.name}</option>
              {/each}
            </select>
          </label>
        </div>
        {#if apiRows.length > 0}
          <div class="api-doc-square">
            {#each apiRows as row}
              <div class="api-doc-row">
                <div class="api-field-panel">
                  <div class="api-field-title">
                    <strong>{row.title}</strong>
                    <span class="badge method-{row.method.toLowerCase()}">{row.method}</span>
                  </div>
                </div>
                <div class="api-curl-panel">
                  <code>{row.cmd}</code>
                  <button on:click={() => copyText(row.title, row.cmd)}>{copiedAPI === row.title ? "Copied" : "Copy cURL"}</button>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </section>
    {:else if activeView === "realtime"}
      <section class="panel"><div class="section-head"><h2>Realtime events</h2><button on:click={() => (events = [])}>Clear</button></div><div class="status-row"><span>Status</span><strong>{realtimeStatus}</strong></div><pre>{JSON.stringify(events, null, 2)}</pre></section>
    {:else if activeView === "settings"}
      <section class="panel">
        <h2>Database settings</h2>
        <div class="settings-list"><div><span>Name</span><strong>{activeProject?.name || "-"}</strong></div><div><span>Path</span><strong>{activeProject?.path || "-"}</strong></div><div><span>Size</span><strong>{formatSize(activeProject?.size)}</strong></div><div><span>Tables</span><strong>{tableCount}</strong></div></div>
        <div class="settings-actions"><h3>Rename database</h3><div class="inline-form"><input bind:value={renameProjectName} placeholder="new_name" /><button class="primary" on:click={renameProject}>Rename</button></div></div>
        <div class="settings-actions"><h3>Backup / Restore</h3><div class="inline-form"><button on:click={downloadBackup}>Download backup</button><input type="file" accept=".db,application/octet-stream" on:change={(e) => (backupFile = e.currentTarget.files?.[0] || null)} /><button class="primary" on:click={restoreBackup}>Restore backup</button></div></div>
        <div class="settings-actions danger-zone"><h3>Delete database</h3><div class="inline-form"><input bind:value={deleteConfirmName} placeholder={activeProject?.name || "database_name"} /><button class="danger" on:click={deleteProject}>Delete</button></div></div>
      </section>
    {/if}
  </section>
</main>

<style>
  :global(body) {
    margin: 0;
    font-family: "Inter", "Segoe UI", ui-sans-serif, system-ui, sans-serif;
    background: #0f1115;
    color: #f3f4f6;
  }
  :global(*) { box-sizing: border-box; }

  .shell {
    display: grid;
    grid-template-columns: 260px minmax(0, 1fr);
    min-height: 100vh;
    background: #0f1115;
  }

  .sidebar {
    background: #111318;
    border-right: 1px solid #20252d;
    padding: 16px 12px;
    display: flex;
    flex-direction: column;
    gap: 18px;
    min-width: 0;
  }

  .brand { display: flex; align-items: center; gap: 10px; padding: 0 8px; height: 34px; letter-spacing: .2px; }
  .bolt { color: #3ecf8e; font-size: 16px; }

  .project-box {
    border: 1px solid #252b35;
    background: #151922;
    border-radius: 10px;
    padding: 10px;
    display: grid;
    gap: 8px;
  }

  nav { display: grid; gap: 4px; }
  nav button, .table-list button, .project-line {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: flex-start;
    gap: 10px;
    background: transparent;
    border: 0;
    color: #a0a7b4;
    padding: 8px 10px;
    border-radius: 8px;
    text-align: left;
    font-weight: 600;
  }
  nav button em { font-style: normal; }
  nav button.active, .table-list button.active, .project-line.active {
    background: #1f2937;
    color: #f9fafb;
  }
  nav button.active span {
    color: #3ecf8e;
  }

  .workspace { padding: 24px; min-width: 0; overflow-x: hidden; background: #0f1115; }
  .topbar {
    display: flex;
    justify-content: space-between;
    gap: 16px;
    align-items: center;
    margin-bottom: 18px;
  }
  .topbar p { margin: 0; color: #94a3b8; font-size: 12px; }
  .topbar h1 { margin: 4px 0 0; font-size: 24px; font-weight: 650; }

  button, input, select, textarea {
    background: #141922;
    color: #e5e7eb;
    border: 1px solid #2a3240;
    border-radius: 8px;
    padding: 9px 10px;
    font-size: 14px;
    min-width: 0;
  }
  label { color: #94a3b8; font-size: 12px; }
  .muted { color: #94a3b8; }
  .primary { background: #1f7a53; border-color: #2b9d6a; }
  .danger { color: #ffb4ad; }
  .icon-button { width: 38px; }
  .create-row, .actions, .controls { display: flex; gap: 8px; }
  .create-row { display: grid; grid-template-columns: minmax(0, 1fr) 38px; }
  .inline-form { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 8px; align-items: center; }
  .controls { margin-bottom: 10px; }
  .controls input { flex: 1; }

  .notice {
    border: 1px solid #1f5b43;
    background: #123425;
    color: #b3f0d3;
    border-radius: 6px;
    padding: 10px 12px;
    margin-bottom: 16px;
  }

  .metrics {
    display: grid;
    grid-template-columns: repeat(4, minmax(120px, 1fr));
    gap: 12px;
    margin-bottom: 16px;
  }
  .metrics div, .panel, .table-card, .schema-builder {
    background: #141922;
    border: 1px solid #252d3a;
    border-radius: 10px;
  }
  .metrics div { padding: 16px; }
  .metrics span { display: block; font-size: 24px; font-weight: 700; }
  .metrics p { margin: 6px 0 0; color: #94a3b8; }
  .split { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; margin-bottom: 16px; }

  .panel { padding: 16px; min-width: 0; }
  .panel h2 { margin: 0 0 12px; }

  .editor-layout { display: grid; grid-template-columns: 220px minmax(0, 1fr); gap: 16px; }
  .table-list { background: #11161f; border: 1px solid #252d3a; border-radius: 10px; padding: 12px; }
  .table-list h2 { margin: 0 0 10px; }
  .table-toolbar {
    display: flex;
    justify-content: space-between;
    gap: 10px;
    align-items: center;
    margin-bottom: 12px;
    padding: 10px;
    border: 1px solid #252d3a;
    border-radius: 10px;
    background: #0f131b;
  }
  .table-toolbar-main {
    display: grid;
    grid-template-columns: auto minmax(240px, 1fr);
    gap: 8px;
    align-items: center;
    flex: 1;
    min-width: 0;
  }
  .toolbar-chip {
    border: 1px solid #2b9d6a;
    color: #c7ffe6;
    background: #133123;
    padding: 6px 10px;
    border-radius: 999px;
    font-size: 12px;
    font-weight: 600;
    white-space: nowrap;
  }
  .table-toolbar-actions {
    display: flex;
    gap: 8px;
    align-items: center;
  }

  .data-grid-shell {
    border: 1px solid #252d3a;
    border-radius: 10px;
    overflow: auto;
    max-height: 420px;
  }
  .data-grid { width: 100%; min-width: 720px; border-collapse: collapse; }
  .data-grid th, .data-grid td { border-bottom: 1px solid #212a36; padding: 9px 10px; text-align: left; }
  .data-grid th { background: #121824; position: sticky; top: 0; z-index: 1; font-size: 12px; color: #9fb0c9; text-transform: uppercase; letter-spacing: .04em; }
  .th-wrap { display: grid; gap: 2px; }
  .th-wrap small { font-size: 10px; font-weight: 500; color: #7f91ab; text-transform: none; letter-spacing: normal; }
  .empty-row { text-align: center; color: #94a3b8; }

  .record-panel {
    border: 1px solid #252d3a;
    border-radius: 10px;
    padding: 16px;
    margin: 14px 0;
    background: #11161f;
  }
  .record-head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
    margin-bottom: 14px;
  }
  .record-head h3 {
    margin: 0;
    font-size: 20px;
    line-height: 1.15;
  }
  .record-head p {
    margin: 6px 0 0;
    font-size: 13px;
  }
  .section-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; margin-bottom: 10px; }
  .section-head h3, .section-head h2 { margin: 0; }
  .record-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 12px; }
  .record-field { display: grid; gap: 6px; border: 1px solid #252d3a; border-radius: 8px; padding: 12px; background: #0f131b; min-height: 108px; align-content: start; }
  .record-label { font-size: 12px; font-weight: 600; color: #e2e8f0; }
  .record-field small { color: #94a3b8; font-size: 11px; text-transform: uppercase; letter-spacing: .03em; }
  .record-field input { margin-top: 2px; }

  pre, textarea { width: 100%; font-family: "SFMono-Regular", Consolas, monospace; }
  pre { background: #0d121c; border: 1px solid #252d3a; border-radius: 10px; padding: 12px; overflow: auto; }

  .forms { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; margin-top: 16px; }
  .forms h3 { margin: 0 0 8px; }
  .form-card {
    border: 1px solid #252d3a;
    border-radius: 10px;
    background: #0f131b;
    padding: 12px;
    display: grid;
    gap: 10px;
  }
  .inline-actions {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  }

  .ghost { background: transparent; border-color: transparent; }
  .ghost:hover { background: rgba(255, 255, 255, 0.05); }
  .primary.small { padding: 4px 10px; font-size: 12px; }
  .full-width { width: 100%; }

  .schema-layout { display: block; }
  .section-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 24px; }
  .section-header h2 { margin: 0; font-size: 28px; font-weight: 700; }

  .schema-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 20px; }
  .table-blueprint {
    background: #161b24;
    border: 1px solid #2a3441;
    border-radius: 12px;
    overflow: hidden;
    display: flex;
    flex-direction: column;
    box-shadow: 0 4px 20px rgba(0, 0, 0, 0.2);
    transition: transform 0.2s, border-color 0.2s;
  }
  .table-blueprint:not(.create-card):hover { border-color: #3e4d61; transform: translateY(-2px); }

  .create-card { border: 1px dashed #3e4d61; background: #0f131b; }
  .create-card .blueprint-header { background: #131922; border-bottom: 1px dashed #3e4d61; }
  .create-card .blueprint-title .icon { color: #3ecf8e; }
  .create-form { padding: 24px !important; display: flex; flex-direction: column; gap: 24px; }
  .field { display: grid; gap: 8px; }
  .field input { font-size: 15px; font-weight: 600; background: #0d1117; border: 1px solid #2a3441; padding: 12px 16px; width: 100%; border-radius: 8px; color: #f3f4f6; }
  .mini-columns { display: flex; flex-direction: column; gap: 12px; }
  
  .mini-col-row-wrapper { display: flex; flex-direction: column; }
  .mini-col-row {
    display: grid;
    grid-template-columns: 1fr 80px auto;
    gap: 8px;
    align-items: center;
    padding: 10px;
    background: #161b24;
    border: 1px solid #252d3a;
    border-radius: 8px;
  }
  .mini-col-row input, .mini-col-row select { padding: 8px; font-size: 13px; border: 0; background: transparent; color: #e2e8f0; }
  .mini-col-row input:focus { background: rgba(255, 255, 255, 0.03); outline: none; }
  .col-actions { display: flex; gap: 4px; }
  .col-actions button { width: 32px; height: 32px; display: flex; align-items: center; justify-content: center; padding: 0; font-size: 14px; }
  .col-actions button.active { color: #3ecf8e; background: rgba(62, 207, 142, 0.1); }

  .fk-settings {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
    padding: 12px;
    background: #0d1117;
    border: 1px solid #252d3a;
    border-top: 0;
    border-radius: 0 0 8px 8px;
    margin-top: -1px;
  }
  .fk-settings select { padding: 6px; font-size: 12px; background: transparent; border: 1px solid #252d3a; color: #94a3b8; }

  .blueprint-header {
    background: #1c232e;
    padding: 12px 16px;
    border-bottom: 1px solid #2a3441;
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .blueprint-title { display: flex; align-items: center; gap: 10px; }
  .blueprint-title .icon { color: #3ecf8e; font-size: 18px; font-weight: bold; }
  .blueprint-title strong { font-size: 16px; color: #f3f4f6; }

  .blueprint-body { padding: 0; }
  .blueprint-cols { display: flex; flex-direction: column; }
  .col-item {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 10px 16px;
    border-bottom: 1px solid #212a36;
  }
  .col-item:last-child { border-bottom: 0; }
  .col-main { display: flex; flex-direction: column; gap: 2px; }
  .col-name { font-size: 14px; font-weight: 500; color: #e2e8f0; }
  .col-type { font-size: 11px; color: #94a3b8; font-family: monospace; }
  .col-badges { display: flex; gap: 4px; }
  .badge {
    font-size: 9px;
    padding: 2px 5px;
    border-radius: 4px;
    font-weight: 700;
    letter-spacing: 0.05em;
  }
  .badge.pk { background: #1e3a8a; color: #bfdbfe; border: 1px solid #2563eb; }
  .badge.fk { background: #581c87; color: #e9d5ff; border: 1px solid #9333ea; }
  .badge.nn { background: #374151; color: #d1d5db; border: 1px solid #4b5563; }
  .badge.method-get { background: #065f46; color: #a7f3d0; }
  .badge.method-post { background: #1e40af; color: #dbeafe; }
  .badge.method-patch { background: #92400e; color: #fef3c7; }
  .badge.method-delete { background: #991b1b; color: #fee2e2; }

  .blueprint-settings { padding: 16px; background: #0f131b; border-top: 1px solid #2a3441; display: grid; gap: 14px; }
  .settings-group { display: grid; gap: 6px; }
  .settings-group label { font-size: 11px; font-weight: 600; text-transform: uppercase; color: #64748b; }

  .link-btn { background: transparent; border: 0; color: #3ecf8e; cursor: pointer; font-weight: 600; padding: 4px 16px; font-size: 13px; text-align: left; width: max-content; }
  .create-form .primary { margin: 0 16px 16px; width: calc(100% - 32px); }

  .api-panel { display: grid; gap: 16px; }
  .api-controls { display: grid; grid-template-columns: 1fr 260px; gap: 12px; }
  .api-controls label { display: grid; gap: 6px; }
  .api-doc-square { border: 1px solid #252d3a; border-radius: 10px; overflow: hidden; }
  .api-doc-row {
    display: grid;
    grid-template-columns: 200px minmax(0, 1fr);
    gap: 0;
    border-bottom: 1px solid #252d3a;
  }
  .api-doc-row:last-child { border-bottom: 0; }
  .api-field-panel { padding: 14px; border-right: 1px solid #252d3a; background: #131822; }
  .api-curl-panel { padding: 14px; background: #0f131b; display: grid; gap: 10px; align-content: center; position: relative; }
  .api-curl-panel button { position: absolute; right: 10px; top: 10px; font-size: 11px; padding: 4px 8px; }
  .api-field-title { display: flex; flex-direction: column; gap: 8px; }
  .api-curl-panel code {
    display: block;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    line-height: 1.45;
    color: #c7d2fe;
    font-size: 12px;
    font-family: "SFMono-Regular", Consolas, monospace;
    padding-right: 80px;
  }

  .api-panel { display: grid; gap: 16px; }
  .api-controls { display: grid; grid-template-columns: 1fr 260px; gap: 12px; }
  .api-controls label { display: grid; gap: 6px; }
  .api-doc-square { border: 1px solid #252d3a; border-radius: 10px; overflow: hidden; }
  .api-doc-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 0;
    border-bottom: 1px solid #252d3a;
  }
  .api-doc-row:last-child { border-bottom: 0; }
  .api-field-panel { padding: 14px; border-right: 1px solid #252d3a; }
  .api-curl-panel { padding: 14px; background: #0f131b; display: grid; gap: 10px; align-content: start; }
  .api-curl-panel p { margin: 0; font-size: 13px; color: #cbd5e1; font-weight: 600; }
  .api-curl-panel button { width: max-content; }
  .api-field-title { display: flex; align-items: center; gap: 8px; margin-bottom: 10px; }
  .api-required {
    font-size: 10px;
    text-transform: uppercase;
    letter-spacing: .04em;
    color: #fde68a;
    border: 1px solid #5b4b1f;
    background: #2a2212;
    border-radius: 999px;
    padding: 2px 6px;
  }
  .api-meta { margin: 0; display: grid; gap: 8px; }
  .api-meta div { display: grid; grid-template-columns: 72px 1fr; gap: 8px; }
  .api-meta dt { color: #94a3b8; font-size: 12px; }
  .api-meta dd { margin: 0; color: #e2e8f0; font-size: 13px; font-family: "SFMono-Regular", Consolas, monospace; }
  .api-curl-panel code {
    display: block;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    line-height: 1.45;
    color: #c7d2fe;
    font-size: 12px;
    font-family: "SFMono-Regular", Consolas, monospace;
  }

  .settings-list { display: grid; gap: 10px; }
  .settings-list div, .status-row {
    display: flex;
    justify-content: space-between;
    gap: 16px;
    border-bottom: 1px solid #252d3a;
    padding-bottom: 10px;
  }
  .settings-actions { margin-top: 18px; }
  .danger-zone { border-top: 1px solid #252d3a; padding-top: 18px; }
  .empty { color: #94a3b8; }

  @media (max-width: 1100px) {
    .metrics { grid-template-columns: repeat(2, minmax(120px, 1fr)); }
    .split { grid-template-columns: 1fr; }
    .editor-layout { grid-template-columns: 1fr; }
  }

  @media (max-width: 900px) {
    .shell { grid-template-columns: 1fr; }
    .workspace { padding: 14px; }
    .topbar { flex-direction: column; align-items: stretch; }
    .forms, .api-controls, .inline-form, .column-row, .column-labels, .table-column-actions { grid-template-columns: 1fr; }
    .api-doc-row { grid-template-columns: 1fr; }
    .api-field-panel { border-right: 0; border-bottom: 1px solid #252d3a; }
    .record-head { flex-direction: column; align-items: stretch; }
    .table-toolbar { flex-direction: column; align-items: stretch; }
    .table-toolbar-main { grid-template-columns: 1fr; }
    .table-toolbar-actions { justify-content: flex-end; }
  }
</style>
