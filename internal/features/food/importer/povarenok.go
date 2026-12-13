// Package importer reads recipe sources for the food module.
//
// This file reads the povarenok datasets from Hugging Face
// (d0rj/povarenok_recipes_detail for recipes, dim/povarenok for likes).
package importer

import (
	"container/heap"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/parquet-go/parquet-go"
)

// Ingredient is one ingredient line of a povarenok recipe: a name and a
// free-text amount ("2 шт.", "по вкусу").
type Ingredient struct {
	Count *string `parquet:"count,optional" json:"count"`
	Name  *string `parquet:"name,optional" json:"name"`
}

// Nutrition is calories and macros of a dish ("100 г блюда" or per portion).
type Nutrition struct {
	Carb    *float64 `parquet:"carb,optional" json:"carb"`
	Fats    *float64 `parquet:"fats,optional" json:"fats"`
	Kcal    *float64 `parquet:"kcal,optional" json:"kcal"`
	Protein *float64 `parquet:"protein,optional" json:"protein"`
}

// NAEValue groups the nutrition blocks the dataset has.
type NAEValue struct {
	Per100g    *Nutrition `parquet:"100 г блюда,optional" json:"per_100g"`
	WholeDish  *Nutrition `parquet:"Готового блюда,optional" json:"whole_dish"`
	PerPortion *Nutrition `parquet:"Порции,optional" json:"per_portion"`
}

// PovarenokRecipe is a row of d0rj/povarenok_recipes_detail plus the likes
// joined from dim/povarenok.
type PovarenokRecipe struct {
	Title                       *string      `parquet:"title,optional" json:"title"`
	PageURL                     *string      `parquet:"page_url,optional" json:"page_url"`
	MainImageURL                *string      `parquet:"main_image_url,optional" json:"main_image_url"`
	Description                 *string      `parquet:"description,optional" json:"description"`
	CreationDatetime            *string      `parquet:"creation_datetime,optional" json:"creation_datetime"`
	Views                       *int64       `parquet:"views,optional" json:"views"`
	Kroshki                     []string     `parquet:"kroshki,list,optional" json:"kroshki"`
	Ingredients                 []Ingredient `parquet:"ingredients,list,optional" json:"ingredients"`
	CookingTime                 *string      `parquet:"cooking_time,optional" json:"cooking_time"`
	PortionsCount               *string      `parquet:"portions_count,optional" json:"portions_count"`
	CookingSteps                []string     `parquet:"cooking_steps,list,optional" json:"cooking_steps"`
	CookingStepsImagesURLs      []string     `parquet:"cooking_steps_images_urls,list,optional" json:"cooking_steps_images_urls"`
	CookingAdditionalImagesURLs []string     `parquet:"cooking_additional_images_urls,list,optional" json:"cooking_additional_images_urls"`
	Purposes                    []string     `parquet:"purposes,list,optional" json:"purposes"`
	Tags                        []string     `parquet:"tags,list,optional" json:"tags"`
	Tastes                      []string     `parquet:"tastes,list,optional" json:"tastes"`
	NAEValue                    *NAEValue    `parquet:"nae_value,optional" json:"nae_value"`
	UserPhotosURLs              []string     `parquet:"user_photos_urls,list,optional" json:"user_photos_urls"`
	RecipeVariantsURLs          []string     `parquet:"recipe_variants_urls,list,optional" json:"recipe_variants_urls"`

	// Likes is joined from dim/povarenok by URL; it is not in the parquet.
	Likes int64 `parquet:"-" json:"likes"`
}

// likeRow is the part of a dim/povarenok row we need.
type likeRow struct {
	Link  *string `parquet:"link,optional"`
	Likes *int64  `parquet:"likes,optional"`
}

// readRows streams every row of a parquet file into fn.
func readRows[T any](path string, fn func(T)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	pf, err := parquet.OpenFile(f, st.Size())
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	r := parquet.NewGenericReader[T](pf)
	defer r.Close()
	buf := make([]T, 64)
	for {
		n, err := r.Read(buf)
		for i := 0; i < n; i++ {
			fn(buf[i])
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
	}
}

// ReadLikes reads dim/povarenok files into a map URL -> likes. The dataset has
// repeated URLs; the largest value wins.
func ReadLikes(paths ...string) (map[string]int64, error) {
	likes := map[string]int64{}
	for _, p := range paths {
		err := readRows(p, func(r likeRow) {
			if r.Link == nil || r.Likes == nil {
				return
			}
			if cur, ok := likes[*r.Link]; !ok || *r.Likes > cur {
				likes[*r.Link] = *r.Likes
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return likes, nil
}

// TopByLikes streams the recipe files and returns the n recipes with the most
// likes (ties: more views, then URL), best first. Recipes whose URL is not in
// likes are ignored. Only n recipes are held in memory.
func TopByLikes(paths []string, likes map[string]int64, n int) ([]PovarenokRecipe, error) {
	h := &recipeHeap{}
	for _, p := range paths {
		err := readRows(p, func(r PovarenokRecipe) {
			if r.PageURL == nil {
				return
			}
			l, ok := likes[*r.PageURL]
			if !ok {
				return
			}
			r.Likes = l
			if h.Len() < n {
				heap.Push(h, r)
			} else if n > 0 && better(r, (*h)[0]) {
				(*h)[0] = r
				heap.Fix(h, 0)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	out := make([]PovarenokRecipe, h.Len())
	copy(out, *h)
	sort.Slice(out, func(i, j int) bool { return better(out[i], out[j]) })
	return out, nil
}

// better reports whether a ranks above b.
func better(a, b PovarenokRecipe) bool {
	if a.Likes != b.Likes {
		return a.Likes > b.Likes
	}
	if av, bv := deref(a.Views), deref(b.Views); av != bv {
		return av > bv
	}
	return deref(a.PageURL) < deref(b.PageURL)
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// recipeHeap is a min-heap on rank: the worst kept recipe is at the root.
type recipeHeap []PovarenokRecipe

func (h recipeHeap) Len() int           { return len(h) }
func (h recipeHeap) Less(i, j int) bool { return better(h[j], h[i]) }
func (h recipeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *recipeHeap) Push(x any)        { *h = append(*h, x.(PovarenokRecipe)) }
func (h *recipeHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}
