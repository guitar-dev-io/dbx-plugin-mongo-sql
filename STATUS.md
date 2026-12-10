# สถานะงาน Mongo SQL (10 ธ.ค. 2026)

งานมีสองส่วน: plugin ใน repo นี้ และ PR ของ DBX ที่เปิดกับ upstream (`t8y2/dbx`)
ยังไม่ได้ push และยังไม่ได้ commit งาน plugin

---

## 1. Plugin (`dbx-plugin-mongo-sql`)

### ทำเสร็จแล้ว (ยังไม่ commit)
| ไฟล์ | สิ่งที่เปลี่ยน |
|---|---|
| `ui/dist/index.html` | ปรับ UI ใหม่ทั้งหน้า และเพิ่ม autocomplete |
| `backend/internal/sqlmongo/translate_test.go` | เพิ่ม `TestQuotedIdentifiers` |

**UI**
- Editor มี syntax highlighting, เลขบรรทัด และปุ่ม Format SQL (⇧⌥F)
- ปรับความสูงของ editor ด้วยการลากได้
- ⌘↵ รันเฉพาะส่วนที่เลือกไว้ หรือคำสั่งที่เคอร์เซอร์อยู่ (ข้ามส่วนที่มีแต่ comment)
- แถบบนบอกว่ากำลังอยู่ database / collection ไหน มีปุ่ม Run, History (เก็บ 40 รายการล่าสุด) และ Format
- ตาราง:
  - แสดง ObjectId และวันที่ (เวลาเครื่อง) ให้อ่านง่าย
  - หัวคอลัมน์บอกชนิดข้อมูล
  - คลิกหัวคอลัมน์เพื่อเรียง
  - คลิกแถวเพื่อเปิดแผงดูเอกสาร ใช้ ↑↓ เลื่อนทีละแถว
  - ดับเบิลคลิกเพื่อคัดลอกค่าในช่อง
- แท็บ Table / JSON / MongoDB query, ช่องค้นหาในผลลัพธ์, ปุ่ม Copy JSON / CSV
- Status bar บอกสถานะการเชื่อมต่อ จำนวนแถว เวลาที่ใช้ และเตือนเมื่อผลถูกตัดที่ 1,000 แถว
- รองรับธีมมืดและสว่าง และจำ SQL, database และความสูงของ editor แยกตามแต่ละ connection

**Autocomplete**
- หลัง `FROM` เสนอรายชื่อ collection
- ที่อื่นเสนอ field ซึ่งได้จากเอกสารตัวอย่าง 100 ตัว (รวม field ซ้อนอย่าง `address.city`) พร้อม keyword และฟังก์ชัน
- ใช้ Ctrl+Space เรียกเมนูเอง, ↑↓ เลือก, Enter หรือ Tab เพื่อใส่
- query ที่มี GROUP BY (หรือมี aggregate แต่ไม่มี GROUP BY): ใน SELECT และ ORDER BY จะเสนอเฉพาะคอลัมน์ที่ group และ alias ภายในวงเล็บของ `SUM(` ฯลฯ และใน WHERE ยังเสนอทุก field
  - เหตุผล: backend ส่งออกเฉพาะคอลัมน์ที่ group กับค่า aggregate ถ้าใช้ field อื่น จะได้ค่าว่างหรือเรียงลำดับผิดแบบเงียบๆ
- การใส่ชื่อ: ชื่อแปลกๆ, ชื่อที่ซ้ำกับ keyword และชื่อที่ขึ้นต้นด้วยตัวเลข จะถูกครอบ backtick ส่วน backtick ในชื่อเขียนซ้อนเป็น ` `` ` ตามกฎ MySQL ของ `xwb1989/sqlparser`

**การทดสอบ**
- `make test` ผ่าน
- UI ทดสอบด้วย headless Chrome กับ bridge จำลองเท่านั้น **ยังไม่ได้ลองใน DBX จริง**

### ยังไม่ได้ทำ
- [ ] Commit
- [ ] ลองใน DBX จริง (แก้แค่ UI ไม่ต้อง build backend ใหม่ แค่รีโหลด plugin)
- [ ] DISTINCT / HAVING / JOIN: translator ภาษา Go ยังไม่รองรับ
  - ทางเลือก: เอา `apps/desktop/src/lib/mongo/mongoSql.ts` (และ `mongoSqlCompletion.ts`) ของ DBX มาใช้ใน UI ของ plugin แล้วให้ backend รับ pipeline ที่แปลงเสร็จแล้วไปรัน

---

## 2. PR ของ DBX (`/Users/anuwat.t/dbx`)

ข้อเท็จจริงที่ควรรู้: DBX มีโหมด SQL สำหรับ MongoDB อยู่ในตัวแล้ว (`mongoSql.ts`) โดยสลับ Shell ↔ SQL ได้ใน connection MongoDB ปกติ PR ทั้งสามตัวต่อยอดจากโหมดนี้

งานรอบนี้แก้ใน worktree แยก ไม่ได้แตะ `/Users/anuwat.t/dbx` (branch `main` ที่มีไฟล์แก้ค้างอยู่ 16 ไฟล์)
ทุก branch merge `origin/main` ล่าสุดแล้ว และ commit แล้วแต่ **ยังไม่ push**
แต่ละ branch ผ่าน test ที่เกี่ยวข้อง, `vue-tsc` และ `oxlint`

| PR | Branch | Worktree | Commit ใหม่ |
|---|---|---|---|
| [#15617](https://github.com/t8y2/dbx/pull/15617) Convert / DISTINCT / HAVING | `feat/mongo-sql-convert` | `/Users/anuwat.t/dbx-convert-fix` | `f56fe05ab` |
| [#15615](https://github.com/t8y2/dbx/pull/15615) Autocomplete (stack บน #15617) | `feat/mongo-sql-autocomplete` | `/Users/anuwat.t/dbx-pr-work` | `2eb2f587b` (merge #15617), `f52457751` |
| [#15616](https://github.com/t8y2/dbx/pull/15616) Tree view | `feat/mongo-tree-view` | `/Users/anuwat.t/dbx-tree-fix` | `4431cee9a` (merge main) |

### #15617: [review ของ zipg](https://github.com/t8y2/dbx/pull/15617#pullrequestreview-6195348261) และ [eryajf ข้อ 4–5](https://github.com/t8y2/dbx/pull/15615#issuecomment-7430880888)
- [x] `SELECT COUNT(*) AS n FROM users HAVING COUNT(*) = 0` คืน `n = 0` ทั้งตอน collection ว่างและตอนที่ WHERE กรองออกหมด
  - ⚠️ **แก้กว้างกว่าที่ขอ**: aggregate ทุกตัวที่ไม่มี GROUP BY จะห่อด้วย `$facet` และใช้แถว default เมื่อผลว่าง (COUNT = 0 ตัวอื่นเป็น NULL) ไม่ใช่เฉพาะตอนมี HAVING ทำให้ pipeline ของ query แบบนี้เปลี่ยนทั้งหมด
- [x] `DISTINCT items[0].price` และ `GROUP BY items[0].price` ใช้ `$arrayElemAt`/`$getField` แบบเดียวกับ accumulator (แบบเดิม `$items.0.price` คืน `[]`)
- [x] ยืนยันทั้งสองข้อกับ MongoDB 7 แล้ว (ใช้ container `mongo:7` ผ่าน finch)
- [x] Toolbar โหมด SQL เหลือปุ่ม shell ปุ่มเดียว คือปุ่ม Convert ที่เปิด dialog ซึ่งมี Copy / Open in new tab / Replace
  - ⚠️ **เอาปุ่ม "Copy generated shell" ซึ่งเป็นของเดิมใน main ออก** อีกทางที่ทำได้คือรวมเป็นปุ่มเดียวที่มี dropdown
- [ ] ภาพหน้าจอปุ่มใหม่และการกด "Open in new tab" ที่ zipg ขอ (ต้องถ่ายจากแอปที่ build จาก branch นี้)

### #15615: [review ของ eryajf วันที่ 5 ธ.ค.](https://github.com/t8y2/dbx/pull/15615#issuecomment-7430880888)
- [x] P1 JOIN ข้าม database: completion กับ compiler ใช้ `mongoSqlJoinDatabase` ตัวเดียวกัน
  - JOIN ที่ไม่ระบุ database อ่านจาก database ของ FROM (ที่ที่ `$lookup` รัน)
  - JOIN ที่ระบุ database อื่นจะถูก compiler ปฏิเสธ และ completion ไม่เสนอ field ให้
- [x] P2 DISTINCT ไม่เสนอ `*` และ aggregate ส่วน query ที่มี GROUP BY เสนอเฉพาะคอลัมน์ที่ group ใน SELECT / HAVING / ORDER BY มี test ที่กดรับทุก candidate แล้วตรวจว่า compile ผ่าน
- [x] P2 ชื่อที่มี backtick ใช้รูปแบบ `"…"` (escape `""` และ `\`) ไม่ตัดตัวอักษรทิ้งอีก
- [x] ไม่ block: รองรับโหมด Manual only และ require-prefix
- [x] ไม่ block: sample field แยกทีละ collection ตัวหนึ่งล้ม ตัวอื่นยังได้
- [ ] Rebase ให้เหลือเฉพาะ commit ของ autocomplete หลังจาก #15617 merge

### #15616: [eryajf วันที่ 5 ธ.ค.](https://github.com/t8y2/dbx/pull/15616#issuecomment-7438901810)
- [x] Resolve conflict กับ main (`DocumentBrowser.vue`: เพิ่ม `ArrowUpDown`; `ContentArea.vue`: export menu ใช้ `resultGridModeActive` และ props ใหม่จาก main)
- [x] ตรวจซ้ำแล้วว่าการแก้ของ review รอบก่อนยังอยู่ครบหลัง merge:
  - [30 พ.ย.](https://github.com/t8y2/dbx/pull/15616#issuecomment-7266104797): production guard, `sourceQualifier`, string ที่หน้าตาเหมือน shell
  - [24 พ.ย.](https://github.com/t8y2/dbx/pull/15616#pullrequestreview-6041126549): Tree แสดงเฉพาะ MongoDB, ตรวจตัวเลขแบบ strict

### ยังไม่ได้ทำ
- [ ] ตัดสินใจเรื่อง ⚠️ สองข้อข้างบน
- [ ] Push ทั้ง 3 branch ขึ้น `fork` (`guitar-dev-io/dbx`)
- [ ] เขียนข้อความตอบ reviewer ในแต่ละ PR
- [ ] ภาพหน้าจอสำหรับ #15617
- [ ] ขอให้ maintainer อนุมัติ CI (PR จาก fork ต้องรอ approve ก่อน CI จะรัน)

### คำสั่งที่ใช้บ่อย
```sh
# ตรวจในแต่ละ worktree
cd apps/desktop && npx vitest run src/lib/mongo src/components/editor src/components/layout
NODE_OPTIONS=--max-old-space-size=8192 npx vue-tsc --noEmit --project apps/desktop/tsconfig.json
npx oxlint --vue-plugin apps/desktop/src --max-warnings=61

# push (เมื่อพร้อม)
git -C /Users/anuwat.t/dbx-convert-fix push fork feat/mongo-sql-convert
git -C /Users/anuwat.t/dbx-pr-work     push fork feat/mongo-sql-autocomplete
git -C /Users/anuwat.t/dbx-tree-fix    push fork feat/mongo-tree-view
```
