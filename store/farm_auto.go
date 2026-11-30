package store

import (
	"context"
	"database/sql"
	"errors"
	"log"
)

// Tự động: một lần gọi làm hết việc của nông trại (docs/superpowers/specs/2026-11-27-farm-orchard-juice-auto-design.md, phần C).

var ErrFarmNothingAuto = &FarmError{"Chưa có việc gì để làm."}

// AutoOpts: cài đặt của một lượt /auto. Crop, KitchenRecipe, JuicerRecipe rỗng thì bỏ qua bước tương
// ứng; BuyFeed: tự mua thức ăn thiếu khi chăm vật nuôi (không thì chỉ dùng thức ăn trong kho);
// Deliver: giao mọi đơn đủ hàng; Sell: bán hàng thừa trong kho (xem autoReserve); Keep: số tối thiểu
// mỗi loại nông sản (kind crop) giữ lại khi bán.
// On: máy chủ tự chạy mỗi phút kể cả khi người chơi offline (FarmAutoTick); FarmAuto bỏ qua On.
type AutoOpts struct {
	On            bool   `json:"on"`
	Crop          string `json:"crop,omitempty"`
	KitchenRecipe string `json:"kitchen_recipe,omitempty"`
	JuicerRecipe  string `json:"juicer_recipe,omitempty"`
	BuyFeed       bool   `json:"buy_feed"`
	Deliver       bool   `json:"deliver"`
	Sell          bool   `json:"sell"`
	Keep          int64  `json:"keep"`
}

// AutoReport: những gì một lượt /auto đã làm. Spent: tổng xu đã trả (hạt giống + thức ăn), số dương.
// Skipped: lý do các bước gặp lỗi nghiệp vụ nên bỏ qua.
type AutoReport struct {
	Bugs      int      `json:"bugs"`
	Harvested int      `json:"harvested"`
	Planted   int      `json:"planted"`
	Watered   int      `json:"watered"`
	Fed       int      `json:"fed"`
	Fruits    int      `json:"fruits"`
	Crafted   int      `json:"crafted"`
	Collected int      `json:"collected"`
	Delivered int      `json:"delivered"`
	Earned    int64    `json:"earned"` // xu từ giao đơn và bán hàng
	Spent     int64    `json:"spent"`
	Skipped   []string `json:"skipped"`
}

func isBusinessErr(err error) bool {
	var fe *FarmError
	return errors.As(err, &fe) || errors.Is(err, ErrInsufficientBalance)
}

func errMsg(err error) string {
	if errors.Is(err, ErrInsufficientBalance) {
		return "Không đủ xu."
	}
	return err.Error()
}

// step chạy fn trong một SAVEPOINT: lỗi thì hoàn lại mọi ghi của bước này. Lỗi nghiệp vụ không thuộc
// silent được ghi vào skipped (kèm nhãn); silent: bước chỉ "không có gì để làm". Lỗi khác (DB) trả về.
func (op *farmOp) step(label string, skipped *[]string, silent []error, fn func() error) error {
	if _, err := op.tx.ExecContext(op.ctx, `SAVEPOINT auto_step`); err != nil {
		return err
	}
	err := fn()
	if err != nil {
		if _, rerr := op.tx.ExecContext(op.ctx, `ROLLBACK TO auto_step`); rerr != nil {
			return rerr
		}
	}
	if _, rerr := op.tx.ExecContext(op.ctx, `RELEASE auto_step`); rerr != nil {
		return rerr
	}
	if err == nil {
		return nil
	}
	if !isBusinessErr(err) {
		return err
	}
	for _, s := range silent {
		if errors.Is(err, s) {
			return nil
		}
	}
	*skipped = append(*skipped, label+": "+errMsg(err))
	return nil
}

func sumItems(m map[string]int64) int {
	var n int64
	for _, q := range m {
		n += q
	}
	return int(n)
}

// add gộp g vào tổng.
func (g *Gained) add(o *Gained) {
	if o == nil {
		return
	}
	g.Xu += o.Xu
	g.XP += o.XP
	g.LevelUp = max(g.LevelUp, o.LevelUp)
	g.Fed += o.Fed
	g.Hungry += o.Hungry
	g.addItems(o.Items)
	for k, v := range o.Bought {
		if g.Bought == nil {
			g.Bought = map[string]int64{}
		}
		g.Bought[k] += v
	}
}

func (g *Gained) addItems(items map[string]int64) {
	for k, v := range items {
		if g.Items == nil {
			g.Items = map[string]int64{}
		}
		g.Items[k] += v
	}
}

// FarmAuto: làm lần lượt mọi việc có thể: bắt sâu, thu hoạch ô chín, chăm chuồng gà rồi đồng cỏ, hái
// vườn cây, thu món đã xong, lấp lò xưởng và máy ép theo công thức đã chọn, giao đơn, bán hàng thừa,
// rồi mới gieo Crop và tưới (tiền bán được dùng mua hạt). Tất cả trong một giao dịch;
// mỗi bước chạy trong SAVEPOINT nên bước lỗi nghiệp vụ không để lại ghi chép dở và chỉ được ghi vào
// Skipped. Lỗi DB thì dừng cả lượt. Không làm được gì thì ErrFarmNothingAuto.
func (s *Store) FarmAuto(ctx context.Context, userID int64, o AutoOpts) (FarmResult, error) {
	res := FarmResult{OwnerID: userID}
	var err error
	res.Wallets, err = s.farmTx(ctx, func(op *farmOp) error {
		g := &Gained{}
		r := &AutoReport{Skipped: []string{}}
		now := op.unix()

		// 1. bắt sâu đã lộ (trước khi thu để ô chín không bị trừ 30%)
		if err := op.step("Bắt sâu", &r.Skipped, []error{ErrFarmNothingBug}, func() error {
			n, err := op.bugAll(userID)
			if err != nil {
				return err
			}
			r.Bugs += n
			return nil
		}); err != nil {
			return err
		}

		// 2. thu hoạch mọi ô chín
		if err := op.step("Thu hoạch", &r.Skipped, nil, func() error {
			plots, err := loadPlots(ctx, op.tx, userID)
			if err != nil {
				return err
			}
			var ripe []plotRow
			for _, p := range plots {
				if p.state(now) == stateRipe {
					ripe = append(ripe, p)
				}
			}
			if len(ripe) == 0 {
				return nil
			}
			hg, n, err := op.harvestPlots(userID, ripe)
			if err != nil {
				return err
			}
			g.add(hg)
			r.Harvested += int(n)
			return nil
		}); err != nil {
			return err
		}

		// 3. chăm chuồng gà rồi đồng cỏ
		for _, b := range []struct{ id, label string }{{"coop", "Chuồng gà"}, {"pasture", "Đồng cỏ"}} {
			if err := op.step(b.label, &r.Skipped, []error{ErrFarmNothingTend, ErrFarmNoFeedStock}, func() error {
				tg, err := op.tendBuilding(userID, b.id, o.BuyFeed)
				if err != nil {
					return err
				}
				g.add(tg)
				r.Fed += tg.Fed
				r.Collected += sumItems(tg.Items)
				r.Spent -= tg.Xu
				return nil
			}); err != nil {
				return err
			}
		}

		// 4. hái cả vườn cây
		if err := op.step("Vườn cây", &r.Skipped, nil, func() error {
			items, xp, lv, err := op.harvestTrees(userID, now)
			if err != nil {
				return err
			}
			g.XP += xp
			g.LevelUp = max(g.LevelUp, lv)
			g.addItems(items)
			r.Fruits += sumItems(items)
			return nil
		}); err != nil {
			return err
		}

		// 5. thu mọi món đã xong của xưởng và máy ép
		if err := op.step("Thu món", &r.Skipped, nil, func() error {
			items, xp, lv, err := op.collectJobs(userID, "")
			if err != nil {
				return err
			}
			g.XP += xp
			g.LevelUp = max(g.LevelUp, lv)
			g.addItems(items)
			r.Collected += sumItems(items)
			return nil
		}); err != nil {
			return err
		}

		// 6. lấp lò theo công thức đã chọn
		for _, f := range []struct{ recipe, building, label string }{
			{o.KitchenRecipe, kitchenID, "Xưởng"}, {o.JuicerRecipe, juicerID, "Máy ép"}} {
			if f.recipe == "" {
				continue
			}
			if err := op.step(f.label, &r.Skipped, nil, func() error {
				if rc, ok := recipeByID(f.recipe); ok && rc.Building != f.building {
					return farmErr("Món %s không làm ở đây.", rc.Name)
				}
				n, err := op.fillSlots(userID, f.recipe)
				if err != nil {
					return err
				}
				r.Crafted += n
				return nil
			}); err != nil {
				return err
			}
		}

		// 7. giao mọi đơn đủ hàng (trước khi bán để hàng cho đơn không bị bán rẻ)
		if o.Deliver {
			if err := op.step("Giao đơn", &r.Skipped, []error{ErrFarmOrderShort}, func() error {
				orders, err := loadOrders(ctx, op.tx, userID)
				if err != nil {
					return err
				}
				for _, od := range orders {
					if len(od.Items) == 0 {
						continue
					}
					dg, err := op.deliverOrder(userID, od)
					if errors.Is(err, ErrFarmOrderShort) {
						continue
					}
					if err != nil {
						return err
					}
					g.XP += dg.XP
					g.LevelUp = max(g.LevelUp, dg.LevelUp)
					r.Delivered++
					r.Earned += dg.Xu
				}
				return nil
			}); err != nil {
				return err
			}
		}

		// 8. bán hàng thừa, giữ lại thức ăn, nguyên liệu và hàng cho đơn
		if o.Sell {
			if err := op.step("Bán hàng", &r.Skipped, nil, func() error {
				xu, err := op.sellSurplus(userID, o)
				r.Earned += xu
				return err
			}); err != nil {
				return err
			}
		}

		// 9. gieo Crop (sau khi bán để có tiền mua hạt)
		if o.Crop != "" {
			if err := op.step("Gieo", &r.Skipped, []error{ErrFarmNoEmptyPlot}, func() error {
				n, err := op.plantAll(userID, o.Crop)
				if err != nil {
					return err
				}
				c, _ := cropByID(o.Crop)
				r.Planted += n
				r.Spent += int64(n) * c.Seed
				return nil
			}); err != nil {
				return err
			}
		}

		// 10. tưới mọi ô đang lớn (kể cả ô vừa gieo)
		if err := op.step("Tưới", &r.Skipped, []error{ErrFarmNothingWater}, func() error {
			n, err := op.waterAll(userID)
			if err != nil {
				return err
			}
			r.Watered += n
			return nil
		}); err != nil {
			return err
		}

		if r.Bugs+r.Harvested+r.Planted+r.Watered+r.Fed+r.Fruits+r.Crafted+r.Collected+r.Delivered == 0 && r.Earned == 0 {
			return ErrFarmNothingAuto
		}
		g.Planted = r.Planted
		g.Watered = r.Watered
		g.Bugs = r.Bugs
		g.Xu = r.Earned - r.Spent
		g.Auto = r
		res.Gained = g
		return nil
	})
	return res, err
}

// autoReserve: số lượng mỗi món cần giữ lại khi tự bán: thức ăn cho 2 bữa của mỗi con vật,
// nguyên liệu cho 4 mẻ của mỗi công thức đã chọn, toàn bộ hàng các đơn đang chờ, cộng thêm
// o.Keep mỗi loại nông sản.
// shortcut: giữ cứng 4 mẻ thay vì theo số lò, đổi khi lò nhiều hơn 4.
func (op *farmOp) autoReserve(userID int64, o AutoOpts) (map[string]int64, error) {
	keep := map[string]int64{}
	for _, it := range Items {
		if it.Kind == "crop" && o.Keep > 0 {
			keep[it.ID] = o.Keep
		}
	}
	animals, err := loadAnimals(op.ctx, op.tx, userID)
	if err != nil {
		return nil, err
	}
	for _, a := range animals {
		keep[a.Kind.Feed] += 2 * a.Kind.FeedQty
	}
	for _, id := range []string{o.KitchenRecipe, o.JuicerRecipe} {
		if rc, ok := recipeByID(id); ok {
			for _, in := range rc.Inputs {
				keep[in.Item] += 4 * in.Qty
			}
		}
	}
	orders, err := loadOrders(op.ctx, op.tx, userID)
	if err != nil {
		return nil, err
	}
	for _, od := range orders {
		for _, it := range od.Items {
			keep[it.Item] += it.Qty
		}
	}
	return keep, nil
}

// sellSurplus: bán phần vượt autoReserve của mọi món trong kho; trả về số xu nhận (trước khi trừ nợ).
func (op *farmOp) sellSurplus(userID int64, o AutoOpts) (int64, error) {
	keep, err := op.autoReserve(userID, o)
	if err != nil {
		return 0, err
	}
	stock, err := loadStock(op.ctx, op.tx, userID)
	if err != nil {
		return 0, err
	}
	f, err := ensureFarm(op.ctx, op.tx, userID)
	if err != nil {
		return 0, err
	}
	pct := int64(100 + farmPerks(levelFor(f.XP)).SellPct)
	var total int64
	for _, it := range Items {
		n := stock[it.ID] - keep[it.ID]
		if n <= 0 {
			continue
		}
		if _, err := op.takeStock(userID, it.ID, n); err != nil {
			return 0, err
		}
		total += sellValue(it, n, pct)
	}
	if total == 0 {
		return 0, nil
	}
	if err := op.earn(userID, total, "Tự động bán hàng"); err != nil {
		return 0, err
	}
	return total, op.bump(userID, "earn", total)
}

// GetFarmAuto: cài đặt tự động đã lưu; chưa lưu thì nil.
func (s *Store) GetFarmAuto(ctx context.Context, userID int64) (*AutoOpts, error) {
	var o AutoOpts
	err := s.db.QueryRowContext(ctx, `SELECT on_, crop, kitchen_recipe, juicer_recipe, buy_feed, deliver, sell, keep
		FROM farm_auto WHERE user_id = ?`, userID).
		Scan(&o.On, &o.Crop, &o.KitchenRecipe, &o.JuicerRecipe, &o.BuyFeed, &o.Deliver, &o.Sell, &o.Keep)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// SaveFarmAuto: lưu cài đặt tự động (thay toàn bộ). Cây/công thức lạ thì từ chối.
func (s *Store) SaveFarmAuto(ctx context.Context, userID int64, o AutoOpts) error {
	if _, ok := cropByID(o.Crop); o.Crop != "" && !ok {
		return farmErr("Không có loại cây này.")
	}
	for _, id := range []string{o.KitchenRecipe, o.JuicerRecipe} {
		if _, ok := recipeByID(id); id != "" && !ok {
			return ErrFarmUnknownRecipe
		}
	}
	if o.Keep < 0 || o.Keep > 9999 {
		return farmErr("Số giữ lại phải từ 0 đến 9999.")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO farm_auto (user_id, on_, crop, kitchen_recipe, juicer_recipe, buy_feed, deliver, sell, keep)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET on_ = excluded.on_, crop = excluded.crop,
			kitchen_recipe = excluded.kitchen_recipe, juicer_recipe = excluded.juicer_recipe,
			buy_feed = excluded.buy_feed, deliver = excluded.deliver, sell = excluded.sell, keep = excluded.keep`,
		userID, o.On, o.Crop, o.KitchenRecipe, o.JuicerRecipe, o.BuyFeed, o.Deliver, o.Sell, o.Keep)
	return err
}

// FarmAutoEvery: khoảng cách giữa hai lượt tự động phía máy chủ của một người.
var FarmAutoEvery int64 = 60

// FarmAutoTick: chạy một lượt FarmAuto cho mọi người bật tự động mà đã quá FarmAutoEvery giây từ lượt trước.
// Trả về ví đã đổi để đẩy cho người chơi. Lỗi của một người chỉ ghi log, không chặn người khác.
func (s *Store) FarmAutoTick(ctx context.Context) ([]Wallet, error) {
	now := s.now().Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM farm_auto WHERE on_ = 1 AND last_run <= ?`, now-FarmAutoEvery)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Wallet
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `UPDATE farm_auto SET last_run = ? WHERE user_id = ?`, now, id); err != nil {
			return out, err
		}
		o, err := s.GetFarmAuto(ctx, id)
		if err != nil || o == nil {
			continue
		}
		if err := s.refillOrders(ctx, id); err != nil { // bình thường chỉ sinh đơn khi người chơi mở nông trại
			log.Printf("farm auto %d: %v", id, err)
			continue
		}
		res, err := s.FarmAuto(ctx, id, *o)
		if err != nil {
			if !errors.Is(err, ErrFarmNothingAuto) && !isBusinessErr(err) {
				log.Printf("farm auto %d: %v", id, err)
			}
			continue
		}
		out = append(out, res.Wallets...)
	}
	return out, nil
}
