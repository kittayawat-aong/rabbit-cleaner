# rabbit-cleaner

เครื่องมือ CLI สำหรับสร้าง ตรวจสอบ และลบ RabbitMQ queues ที่ RabbitMQ สร้างชื่อให้อัตโนมัติ (`amq.gen-*`)

## ความต้องการ

- Go 1.26 หรือใหม่กว่า
- RabbitMQ Management API สำหรับคำสั่ง `list`, `count` และ `cleanup`
- RabbitMQ AMQP endpoint สำหรับคำสั่ง `create`

## การตั้งค่า

สร้างไฟล์ `.env` ที่ root ของโปรเจกต์:

```dotenv
RABBITMQ_URL=amqp://USER:PASSWORD@rabbitmq.example.com:5672/
RABBITMQ_API=https://rabbitmq.example.com
RABBITMQ_USER=USER
RABBITMQ_PASS=PASSWORD
```

โปรแกรมโหลด `.env` อัตโนมัติ และค่าจากไฟล์นี้จะเขียนทับ environment variables ชื่อเดียวกันที่มีอยู่ใน shell

หน้าที่ของแต่ละค่า:

- `RABBITMQ_URL`: AMQP connection URL ใช้เฉพาะคำสั่ง `create`
- `RABBITMQ_API`: URL หลักของ Management API โดยไม่ต้องใส่ `/api` ต่อท้าย
- `RABBITMQ_USER`: username สำหรับ Management API
- `RABBITMQ_PASS`: password สำหรับ Management API

อย่า commit หรือ push ไฟล์ `.env` เพราะมี credentials จริง

## การใช้งาน

### นับ queues

```sh
go run . count
```

แสดงจำนวน queue ทั้งหมด, จำนวน queue ที่ขึ้นต้นด้วย `amq.gen-` และจำนวน queue ที่เข้าเงื่อนไข cleanup

### แสดงรายการ generated queues

```sh
go run . list
```

แสดงเฉพาะ queue ที่ชื่อขึ้นต้นด้วย `amq.gen-` พร้อมจำนวน messages, consumers และ vhost

### ตรวจสอบ queues ที่พร้อมลบ

```sh
go run . cleanup
```

คำสั่งนี้เป็น dry run และจะไม่ลบข้อมูล โดย queue ต้องเข้าเงื่อนไขทั้งหมดต่อไปนี้:

- ชื่อขึ้นต้นด้วย `amq.gen-`
- ไม่มี consumer (`consumers == 0`)
- ไม่มี message (`messages == 0`)

### ลบ cleanup candidates

```sh
go run . cleanup --delete
```

คำสั่งนี้ลบ queue จริง ควรรัน `cleanup` แบบ dry run และตรวจสอบรายการก่อนเสมอ

### สร้าง durable generated queues สำหรับทดสอบ

```sh
go run . create --count 100
```

จำนวนเริ่มต้นคือ 100 queues แต่ละ queue เป็น durable, ไม่ auto-delete และกำหนด `x-max-length=5` กับ `x-overflow=drop-head`

ตัวอย่างสร้าง 10 queues:

```sh
go run . create --count 10
```

## สรุปคำสั่ง

| คำสั่ง | การทำงาน | มีการแก้ไข RabbitMQ |
|---|---|---|
| `go run . count` | นับ queues | ไม่ |
| `go run . list` | แสดง generated queues | ไม่ |
| `go run . cleanup` | preview queues ที่พร้อมลบ | ไม่ |
| `go run . cleanup --delete` | ลบ cleanup candidates | มี |
| `go run . create --count N` | สร้าง queues สำหรับทดสอบ | มี |

## การแก้ปัญหาเบื้องต้น

### `RABBITMQ_API is required`

ตรวจว่า `.env` อยู่ที่ root ของโปรเจกต์และมี `RABBITMQ_API`

### `401 Unauthorized`

ตรวจ `RABBITMQ_USER` และ `RABBITMQ_PASS` รวมถึง user tag และ permissions ใน RabbitMQ โดยคำสั่งที่อ่าน queues ทุก vhost อาจต้องใช้ user ที่มีสิทธิ์เพียงพอ

### ลบ queue ไม่สำเร็จ

ตรวจว่า user มี configure/write/read permission บน vhost ของ queue และ Management API ตอบสนองตามปกติ โปรแกรมจะแสดงผล `FAIL` แยกแต่ละ queue โดยไม่หยุดลบรายการถัดไป
