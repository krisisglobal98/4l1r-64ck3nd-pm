package formsetting

// Forms are the forms that can be set, with their fields, default modes and relations. Keys are those the form
// sends; a line field is "lines.<key>". Needs names the fields a field cannot work without, "<form>:<key>" for a field
// of another form: while the field shows, those may not be hidden (a value pointing to nothing would be left behind).
var Forms = []Form{
	{Key: "ff.operation", Name: "Operation", Module: "Freight Forwarding", Desc: "Data job: rute, pihak pengiriman, muatan, dokumen, dan biaya.", Fields: []Field{
		{Key: "jobDate", Label: "Date", Group: "Informasi job", Locked: true, Mode: Required},
		{Key: "jobType", Label: "Jenis job", Group: "Informasi job", Mode: Show},
		{Key: "freightType", Label: "Freight Type", Group: "Informasi job", Mode: Show},
		{Key: "serviceTypeCode", Label: "Layanan", Group: "Informasi job", Mode: Show},
		{Key: "incotermCode", Label: "Incoterm", Group: "Informasi job", Mode: Show},
		{Key: "salesPersonCode", Label: "Marketing", Group: "Informasi job", Mode: Show},
		{Key: "customers", Label: "Customer", Group: "Customer", Locked: true, Mode: Required},
		{Key: "originPortCode", Label: "Port of Origin", Group: "Rute & jadwal", Locked: true, Mode: Required},
		{Key: "dischargePortCode", Label: "Port of Discharging", Group: "Rute & jadwal", Locked: true, Mode: Required},
		{Key: "vessel", Label: "Vessel", Group: "Rute & jadwal", Mode: Show},
		{Key: "voyage", Label: "Voyage", Group: "Rute & jadwal", Mode: Show, Needs: []string{"vessel"}},
		{Key: "etd", Label: "Estimate Time Departure", Group: "Rute & jadwal", Mode: Show},
		{Key: "eta", Label: "Estimate Time Arrival", Group: "Rute & jadwal", Mode: Show},
		{Key: "stuffingDate", Label: "Stuffing Date", Group: "Rute & jadwal", Mode: Show},
		{Key: "shipperCode", Label: "Shipper", Group: "Pihak pengiriman", Mode: Show},
		{Key: "consigneeCode", Label: "Consignee", Group: "Pihak pengiriman", Mode: Show},
		{Key: "notifyPartyCode", Label: "Notify party", Group: "Pihak pengiriman", Mode: Show},
		{Key: "agentCode", Label: "Agen", Group: "Pihak pengiriman", Mode: Show},
		{Key: "carrierCode", Label: "Pelayaran / maskapai", Group: "Pihak pengiriman", Mode: Show},
		{Key: "commodityCode", Label: "Komoditas", Group: "Muatan", Mode: Show},
		{Key: "grossWeightKg", Label: "Berat kotor (kg)", Group: "Muatan", Mode: Show},
		{Key: "volumeCbm", Label: "Volume (m³)", Group: "Muatan", Mode: Show},
		{Key: "descriptionOfGoods", Label: "Description of Goods", Group: "Muatan", Mode: Show},
		{Key: "stuffingNote", Label: "Stuffing Note", Group: "Muatan", Mode: Show},
		{Key: "documents", Label: "Items (dokumen)", Group: "Items", Mode: Show},
		{Key: "parties", Label: "Party / Meas", Group: "Party / Meas", Mode: Show},
		{Key: "charges", Label: "Detail of Charges", Group: "Detail of Charges", Mode: Show},
		{Key: "operationRemarks", Label: "Operation Remarks", Group: "Catatan", Mode: Show},
		{Key: "instruction", Label: "Instruction", Group: "Catatan", Mode: Show},
	}},
	// Pricing: charge, vendor and qty are core (always there, even empty); currency, price and rate are required by
	// default (checked when a pricing is submitted) and may be shown only or hidden, with the columns built on them.
	{Key: "ff.pricing", Name: "Pricing", Module: "Freight Forwarding", Desc: "Biaya beli per baris: vendor, harga, kurs, dan PPh.", Fields: []Field{
		{Key: "lines", Label: "Detail of Charges", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.chargeCode", Label: "Biaya", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.vendorCode", Label: "Vendor", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.qty", Label: "Qty", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.unitCode", Label: "Unit", Group: "Detail of Charges", Mode: Show},
		{Key: "lines.currencyCode", Label: "Mata uang", Group: "Detail of Charges", Mode: Required},
		{Key: "lines.unitPrice", Label: "Harga satuan", Group: "Detail of Charges", Mode: Required},
		{Key: "lines.exchangeRate", Label: "Kurs", Group: "Detail of Charges", Mode: Required, Needs: []string{"lines.currencyCode"}},
		{Key: "lines.amount", Label: "Kolom Jumlah", Group: "Detail of Charges", Mode: Show, Modes: showHide, Needs: []string{"lines.unitPrice"}},
		{Key: "lines.amountIdr", Label: "Kolom Jumlah IDR", Group: "Detail of Charges", Mode: Show, Modes: showHide, Needs: []string{"lines.amount", "lines.exchangeRate"}},
		{Key: "lines.pphCode", Label: "PPh", Group: "Detail of Charges", Mode: Show},
		{Key: "remarks", Label: "Pricing Remarks", Group: "Catatan", Mode: Show},
		{Key: "instruction", Label: "Instruction", Group: "Catatan", Mode: Show},
	}},
	// Marketing: what invoices bill. The terms (the invoice's due date), the Bill To (whom each line bills) and the
	// selling price of a line are core; the tax rate (KMK) follows the PPN of a foreign line.
	{Key: "ff.marketing", Name: "Marketing", Module: "Freight Forwarding", Desc: "Harga jual, Bill To, term of payment, PPN, reimbursement, dan reimbursement commission.", Fields: []Field{
		{Key: "paymentTermCodes", Label: "Term of Payment", Group: "Penagihan", Locked: true, Mode: Required},
		{Key: "billTo", Label: "Bill To", Group: "Penagihan", Locked: true, Mode: Required},
		{Key: "billTo.address", Label: "Alamat Bill To", Group: "Penagihan", Mode: Show},
		{Key: "lines", Label: "Detail of Charges", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.chargeCode", Label: "Biaya", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.billToCode", Label: "Bill To baris", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.qty", Label: "Qty", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.currencyCode", Label: "Mata uang", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.unitPrice", Label: "Harga satuan", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.exchangeRate", Label: "Kurs", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.unitCode", Label: "Unit", Group: "Detail of Charges", Mode: Show},
		// Every selling charge has its PPN (none chosen: NON PPN), one kind per invoice: core.
		{Key: "lines.ppnCode", Label: "PPN (dan kurs pajak)", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "reimbursements", Label: "Reimbursement", Group: "Reimbursement", Mode: Show, Modes: showHide},
		// The reimbursement's vendor is filled on Pricing (as LKT); Marketing shows it.
		{Key: "lines.vendorCode", Label: "Vendor reimbursement (diisi Pricing)", Group: "Reimbursement", Mode: Show, Needs: []string{"reimbursements"}},
		// Reimbursement Commission (LKT's RC Detail): commission a vendor owes for the job.
		{Key: "commissions", Label: "Reimbursement Commission", Group: "Reimbursement Commission", Mode: Show, Modes: showHide},
		{Key: "remarks", Label: "Marketing Remarks", Group: "Catatan", Mode: Show},
		{Key: "instruction", Label: "Instruction", Group: "Catatan", Mode: Show},
	}},
	// Invoice (charges): the date, the lines billed and the term (due date) are core; columns of the lines follow what
	// Marketing keeps.
	{Key: "ff.invoice", Name: "Invoice", Module: "Freight Forwarding", Desc: "Invoice biaya jual: faktur pajak, rekening bank, catatan, kolom baris.", Fields: []Field{
		{Key: "invoiceDate", Label: "Tanggal invoice", Group: "Invoice", Locked: true, Mode: Required},
		{Key: "receivableSeqs", Label: "Baris yang ditagih", Group: "Invoice", Locked: true, Mode: Required},
		{Key: "paymentTermCode", Label: "Term of Payment", Group: "Invoice", Locked: true, Mode: Required},
		{Key: "reuseInvoiceNo", Label: "Pakai ulang nomor void", Group: "Invoice", Mode: Show, Modes: showHide},
		{Key: "lines.unit", Label: "Kolom Unit", Group: "Baris invoice", Mode: Show, Modes: showHide, Needs: []string{"ff.marketing:lines.unitCode"}},
		{Key: "lines.ppn", Label: "Kolom PPN, DPP, nilai PPN", Group: "Baris invoice", Mode: Show, Modes: showHide},
		{Key: "taxInvoiceNo", Label: "No. faktur pajak", Group: "Pajak & pembayaran", Mode: Show, Needs: []string{"lines.ppn"}},
		{Key: "bankAccountCode", Label: "Rekening bank (dicetak)", Group: "Pajak & pembayaran", Mode: Show},
		{Key: "remarks", Label: "Catatan invoice", Group: "Catatan", Mode: Show},
	}},
	// Invoice Reimbursement: costs passed on (no PPN, no faktur); its lines are Marketing's reimbursements.
	{Key: "ff.invoiceReimbursement", Name: "Invoice Reimbursement", Module: "Freight Forwarding", Desc: "Penagihan kembali biaya talangan: rekening bank, catatan, kolom baris.", Fields: []Field{
		{Key: "invoiceDate", Label: "Tanggal invoice", Group: "Invoice", Locked: true, Mode: Required},
		{Key: "receivableSeqs", Label: "Baris yang ditagih", Group: "Invoice", Locked: true, Mode: Required},
		{Key: "paymentTermCode", Label: "Term of Payment", Group: "Invoice", Locked: true, Mode: Required},
		{Key: "reuseInvoiceNo", Label: "Pakai ulang nomor void", Group: "Invoice", Mode: Show, Modes: showHide},
		{Key: "lines.vendor", Label: "Kolom Vendor", Group: "Baris invoice", Mode: Show, Modes: showHide, Needs: []string{"ff.marketing:lines.vendorCode"}},
		{Key: "lines.unit", Label: "Kolom Unit", Group: "Baris invoice", Mode: Show, Modes: showHide, Needs: []string{"ff.marketing:lines.unitCode"}},
		{Key: "bankAccountCode", Label: "Rekening bank (dicetak)", Group: "Pembayaran", Mode: Show},
		{Key: "remarks", Label: "Catatan invoice", Group: "Catatan", Mode: Show},
	}},
	// Invoice Receipt (tanda terima) of an approved invoice: the date and the receiver are core.
	{Key: "ff.invoiceReceipt", Name: "Invoice Receipt", Module: "Freight Forwarding", Desc: "Tanda terima invoice oleh customer: no. form, catatan, data invoice yang ditampilkan.", Fields: []Field{
		{Key: "receiptDate", Label: "Tanggal terima", Group: "Tanda terima", Locked: true, Mode: Required},
		{Key: "receiver", Label: "Penerima", Group: "Tanda terima", Locked: true, Mode: Required},
		{Key: "formNo", Label: "No. form", Group: "Tanda terima", Mode: Show},
		{Key: "notes", Label: "Catatan", Group: "Tanda terima", Mode: Show},
		{Key: "invoice.bank", Label: "Rekening bank invoice", Group: "Data invoice (khusus baca)", Mode: Show, Modes: showHide,
			Needs: []string{"ff.invoice:bankAccountCode", "ff.invoiceReimbursement:bankAccountCode"}},
	}},
	// Job Sheet: read only, what the job holds from every stage. Each field shown needs its source to be kept.
	{Key: "ff.jobsheet", Name: "Job Sheet", Module: "Freight Forwarding", Desc: "Ringkasan job (khusus baca): data dari Operation, Pricing, Marketing, dan Invoice.", Fields: []Field{
		{Key: "customer", Label: "Customer", Group: "Pengiriman", Locked: true, Mode: Required},
		{Key: "ports", Label: "Port of Origin / Discharging", Group: "Pengiriman", Locked: true, Mode: Required},
		{Key: "etdEta", Label: "ETD / ETA", Group: "Pengiriman", Mode: Show, Modes: showHide, Needs: []string{"ff.operation:etd", "ff.operation:eta"}},
		{Key: "descriptionOfGoods", Label: "Description of Goods", Group: "Pengiriman", Mode: Show, Modes: showHide, Needs: []string{"ff.operation:descriptionOfGoods"}},
		{Key: "parties", Label: "Party / Meas", Group: "Pengiriman", Mode: Show, Modes: showHide, Needs: []string{"ff.operation:parties"}},
		{Key: "references", Label: "References (dokumen)", Group: "Pengiriman", Mode: Show, Modes: showHide, Needs: []string{"ff.operation:documents"}},
		{Key: "invoice", Label: "Invoice, Bill To, Terms of Payment", Group: "Penagihan", Locked: true, Mode: Required},
		{Key: "bank", Label: "Bank", Group: "Penagihan", Mode: Show, Modes: showHide, Needs: []string{"ff.invoice:bankAccountCode"}},
		{Key: "marketing", Label: "Marketing", Group: "Penagihan", Mode: Show, Modes: showHide, Needs: []string{"ff.operation:salesPersonCode"}},
		{Key: "operationBy", Label: "Operation By", Group: "Penagihan", Mode: Show, Modes: showHide},
		{Key: "remarks", Label: "Remarks (invoice)", Group: "Penagihan", Mode: Show, Modes: showHide, Needs: []string{"ff.invoice:remarks"}},
		{Key: "payables", Label: "Payables (biaya beli)", Group: "Payables", Locked: true, Mode: Required},
		{Key: "payables.vendor", Label: "Kolom Vendor", Group: "Payables", Mode: Show, Modes: showHide},
		{Key: "payables.unit", Label: "Kolom Unit", Group: "Payables", Mode: Show, Modes: showHide, Needs: []string{"ff.pricing:lines.unitCode"}},
		{Key: "payables.price", Label: "Kolom harga dan total (USD / IDR)", Group: "Payables", Mode: Show, Modes: showHide, Needs: []string{"ff.pricing:lines.unitPrice", "ff.pricing:lines.exchangeRate"}},
		{Key: "receivables", Label: "Receivables (biaya jual)", Group: "Receivables", Locked: true, Mode: Required},
		{Key: "receivables.tax", Label: "Kolom Tax dan VAT", Group: "Receivables", Mode: Show, Modes: showHide},
		{Key: "receivables.unit", Label: "Kolom Unit", Group: "Receivables", Mode: Show, Modes: showHide, Needs: []string{"ff.marketing:lines.unitCode"}},
	}},
	// Buku Tamu: the desk's registration form. What a kind of visitor (Jenis Tamu) adds — the company required, an
	// identity seen — is read from that master, not set here.
	{Key: "visitor.registration", Name: "Registrasi Tamu", Module: "Buku Tamu", Desc: "Data tamu dan kunjungannya di meja penerimaan.", Fields: []Field{
		{Key: "name", Label: "Nama lengkap", Group: "Tamu", Locked: true, Mode: Required},
		{Key: "companyName", Label: "Perusahaan / instansi", Group: "Tamu", Mode: Show},
		{Key: "phone", Label: "Nomor HP", Group: "Tamu", Mode: Show},
		{Key: "email", Label: "Email", Group: "Tamu", Mode: Show},
		{Key: "visitorTypeCode", Label: "Jenis tamu", Group: "Kunjungan", Locked: true, Mode: Required},
		{Key: "purposeCode", Label: "Tujuan kunjungan", Group: "Kunjungan", Locked: true, Mode: Required},
		{Key: "host", Label: "PIC atau unit tujuan", Group: "Kunjungan", Locked: true, Mode: Required},
		{Key: "note", Label: "Catatan", Group: "Kunjungan", Mode: Show},
	}},
	// Ticket Support: the reporter's form. Category, title and description always show; what a category adds (its
	// extra fields) is read from Kategori Tiket, not set here.
	{Key: "ticket.create", Name: "Buat Tiket", Module: "Ticket Support", Desc: "Isian pelapor saat membuat tiket bantuan.", Fields: []Field{
		{Key: "categoryCode", Label: "Kategori", Group: "Tiket", Locked: true, Mode: Required},
		{Key: "subject", Label: "Judul", Group: "Tiket", Locked: true, Mode: Required},
		{Key: "description", Label: "Uraian", Group: "Tiket", Locked: true, Mode: Required},
		{Key: "impact", Label: "Dampak", Group: "Tiket", Mode: Show},
		{Key: "urgency", Label: "Urgensi", Group: "Tiket", Mode: Show},
		{Key: "attachments", Label: "Lampiran", Group: "Tiket", Mode: Show},
		{Key: "workLocationCode", Label: "Lokasi kerja", Group: "Lokasi & kontak", Mode: Show},
		{Key: "place", Label: "Ruangan / tempat", Group: "Lokasi & kontak", Mode: Show},
		{Key: "assetTag", Label: "Perangkat / nomor aset", Group: "Lokasi & kontak", Mode: Show},
		{Key: "contactPhone", Label: "Nomor yang bisa dihubungi", Group: "Lokasi & kontak", Mode: Show},
	}},
	// Phone Extension: what the contact card and the search results show of a person. Name and extension always show;
	// the rest a company may hide (personal data is shown only as far as calling needs it).
	{Key: "phone.card", Name: "Kartu Kontak", Module: "Phone Extension", Desc: "Data orang yang tampil di hasil pencarian dan kartu kontak direktori.", Fields: []Field{
		{Key: "name", Label: "Nama", Group: "Orang", Locked: true, Mode: Required},
		{Key: "jobTitle", Label: "Jabatan", Group: "Orang", Mode: Show},
		{Key: "unit", Label: "Unit kerja", Group: "Orang", Mode: Show},
		{Key: "email", Label: "Email kantor", Group: "Orang", Mode: Show},
		{Key: "extension", Label: "Nomor ekstensi", Group: "Kontak", Locked: true, Mode: Required},
		{Key: "location", Label: "Gedung, lantai, ruangan", Group: "Kontak", Mode: Show},
	}},
}

// showHide: a read-only field (a column, a figure shown from another form) only shows or hides.
var showHide = []string{Show, Hidden}
