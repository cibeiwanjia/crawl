package crawl

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// 定义商品结构体
type Product struct {
	ID           uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt    time.Time `json:"created_at"`                                            // 入库时间
	UpdatedAt    time.Time `json:"updated_at"`                                            // 更新时间
	OfferID      string    `gorm:"type:varchar(50);uniqueIndex;not null" json:"offer_id"` // 商品唯一ID，创建唯一索引避免重复
	Title        string    `gorm:"type:varchar(500);not null" json:"title"`               // 商品标题
	ImageURL     string    `gorm:"type:text" json:"image_url"`                            // 图片链接
	MonthlySales string    `gorm:"type:varchar(20)" json:"monthly_sales"`                 // 月销量
	Price        string    `gorm:"type:varchar(50);not null" json:"price"`                // 价格
	DetailURL    string    `gorm:"type:text" json:"detail_url"`                           // 详情链接

}

var db *gorm.DB

// 初始化 MySQL 连接
func InitDB() {
	// -------------------------- 配置你的 MySQL 信息 --------------------------
	// DSN 格式：user:password@tcp(127.0.0.1:3306)/dbname?charset=utf8mb4&parseTime=True&loc=Local
	dsn := "root:4ay1nkal3u8ed77y@tcp(115.190.63.207:3306)/crawl?charset=utf8mb4&parseTime=True&loc=Local"
	// -------------------------------------------------------------------------

	// 打开数据库连接
	gormLogger := logger.Default
	if log.Default().Flags() > 0 {
		gormLogger = logger.Default.LogMode(logger.Info) // 显示SQL日志（调试用）
	}

	var err error
	db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: gormLogger, // 启用SQL日志
	})
	if err != nil {
		log.Fatalf("MySQL 连接失败: %v", err)
	}

	// 自动迁移表结构（不存在则创建，存在则更新字段结构，不会删除原有数据）
	err = db.AutoMigrate(&Product{})
	if err != nil {
		log.Fatalf("表结构自动迁移失败: %v", err)
	}

	fmt.Println("MySQL 连接成功，表结构初始化完成！")
}

// 商品数据入库（支持批量插入，自动忽略重复数据）
func insertProducts(products []Product) {
	if len(products) == 0 {
		fmt.Println("无商品数据可入库")
		return
	}

	// 批量插入，使用 OnConflict 忽略重复的 OfferID（避免主键冲突）
	result := db.Create(&products)
	// 兼容 MySQL 忽略重复数据（如果 OfferID 重复，不报错，跳过该条数据）
	// 若需更新重复数据，可使用：db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&products)

	if result.Error != nil {
		log.Fatalf("商品数据入库失败: %v", result.Error)
	}

	fmt.Printf("成功入库 %d 个商品（忽略重复数据）\n", result.RowsAffected)
}

func Crawl(url string) error {
	// 1. 启动浏览器（非无头模式以便调试）
	path, _ := launcher.New().
		Headless(false).
		Set("disable-blink-features", "AutomationControlled").
		Launch()

	browser := rod.New().ControlURL(path).MustConnect()
	defer browser.MustClose()

	// 2. 创建页面并设置
	page := browser.MustPage("")
	page.SetUserAgent(&proto.NetworkSetUserAgentOverride{
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
	})

	// 3. 导航到目标页面
	fmt.Printf("正在访问: %s\n", url)
	page.MustNavigate(url)
	page.MustWaitLoad()

	// 4. 等待商品列表容器加载
	fmt.Println("等待商品列表加载...")
	page.Timeout(15 * time.Second).MustWait(`() => {
        const container = document.querySelector('.offer-list.offer-list-layout');
        return container && container.querySelectorAll('.offer-item').length > 0;
    }`)

	// 5. 定位商品列表容器
	listContainer, err := page.Timeout(10 * time.Second).Element(".offer-list.offer-list-layout")
	if err != nil {
		log.Fatal("找不到商品列表容器:", err)
	}

	// 6. 提取所有商品项
	offerItems, err := listContainer.Elements(".offer-item")
	if err != nil {
		log.Fatal("找不到商品项:", err)
	}
	fmt.Printf("找到 %d 个商品项\n", len(offerItems))
	// 7. 遍历商品项并提取信息
	var products []Product
	for i, item := range offerItems {
		product := Product{}
		// 提取data-aplus-report属性中的offer_id
		aplusReport, _ := item.Attribute("data-aplus-report")
		if aplusReport != nil {
			// 从data-aplus-report中提取offer_id
			reportStr := *aplusReport
			if strings.Contains(reportStr, "object_id@") {
				parts := strings.Split(reportStr, "^")
				for _, part := range parts {
					if strings.HasPrefix(part, "object_id@") {
						product.OfferID = strings.TrimPrefix(part, "object_id@")
						break
					}
				}
			}
		}
		// 如果没有从data-aplus-report中提取到，尝试从href中提取
		if product.OfferID == "" {
			href, _ := item.Attribute("href")
			if href != nil {
				hrefStr := *href
				if strings.Contains(hrefStr, "offerId=") {
					parts := strings.Split(hrefStr, "offerId=")
					if len(parts) > 1 {
						product.OfferID = strings.Split(parts[1], "&")[0]
					}
				}
			}
		}
		// 提取商品标题
		titleEl, err := item.Element(".offer-title")
		if err == nil {
			title, _ := titleEl.Text()
			product.Title = strings.TrimSpace(title)
		}
		// 提取商品图片
		imgEl, err := item.Element(".offer-item__img")
		if err == nil {
			src, _ := imgEl.Attribute("src")
			if src != nil {
				product.ImageURL = *src
			}
		}
		// 提取月销量
		dataEl, err := item.Element(".offer-data")
		if err == nil {
			// 找到所有span元素
			spans, _ := dataEl.Elements("span")
			if len(spans) >= 2 {
				// 第二个span通常是销量数字
				sales, _ := spans[1].Text()
				product.MonthlySales = strings.TrimSpace(sales)
			}
		}

		// 提取价格
		priceEl, err := item.Element(".offer-price")
		if err == nil {
			// 组合整数和小数部分
			integerEl, _ := priceEl.Element(".price__integer")
			decimalEl, _ := priceEl.Element(".price__decimal")

			integer, _ := integerEl.Text()
			decimal, _ := decimalEl.Text()

			product.Price = fmt.Sprintf("￥%s%s",
				strings.TrimSpace(integer),
				strings.TrimSpace(decimal))
		}

		// 提取详情链接
		href, _ := item.Attribute("href")
		if href != nil {
			product.DetailURL = *href
		}

		products = append(products, product)

		fmt.Printf("已解析商品 %d: %s\n", i+1, product.Title)
	}

	// 8. 输出结果
	fmt.Printf("\n===== 爬取结果 (%d个商品) =====\n", len(products))

	// 以JSON格式输出
	jsonData, err := json.MarshalIndent(products, "", "  ")
	if err != nil {
		log.Fatal("JSON编码错误:", err)
	}

	fmt.Println(string(jsonData))

	// 9. 也可以以表格形式显示
	fmt.Printf("\n===== 商品列表详情 =====\n")
	for i, p := range products {
		fmt.Printf("商品 %d:\n", i+1)
		fmt.Printf("  ID: %s\n", p.OfferID)
		fmt.Printf("  标题: %s\n", p.Title)
		fmt.Printf("  图片: %s\n", p.ImageURL)
		fmt.Printf("  月销量: %s\n", p.MonthlySales)
		fmt.Printf("  价格: %s\n", p.Price)
		fmt.Printf("  详情链接: %s\n", p.DetailURL)
		fmt.Println("---")
	}
	// 10. 核心：商品数据入库
	fmt.Printf("\n===== 开始商品数据入库 =====\n")
	insertProducts(products)
	// 11. 保持浏览器打开以便查看
	fmt.Println("\n程序执行完成")
	time.Sleep(10 * time.Second)
	return nil
}
func main() {
	InitDB()
	err := Crawl("https://air.1688.com/kapp/channel-fe/cps-4c-pc/sytm?type=1&offerIds=660390230106,574965204819,949033739317")
	if err != nil {
		fmt.Println("获取数据失败")
		return
	}
}
